package discordgo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

// AccountType distinguishes bot API sessions from user-account sessions.
type AccountType uint8

const (
	AccountBot AccountType = iota
	AccountUser
)

// userProtectedHeaders are the REST headers that describe the user client
// identity and cannot be overridden per request.
var userProtectedHeaders = []string{
	"Authorization",
	"User-Agent",
	"X-Super-Properties",
	"Cookie",
	"Origin",
	"Referer",
}

// identityHeaderValues snapshots every header present on the request, grouped
// case-insensitively with sorted values, and always includes the protected
// headers so per-request options can neither rewrite a snapshot-supplied
// identity header nor add a protected header that was absent.
func identityHeaderValues(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h)+len(userProtectedHeaders))
	for _, key := range userProtectedHeaders {
		out[strings.ToLower(key)] = nil
	}
	for k, vals := range h {
		name := strings.ToLower(strings.TrimSpace(k))
		out[name] = append(out[name], vals...)
	}
	for name, vals := range out {
		sort.Strings(vals)
		out[name] = vals
	}
	return out
}

// sameInterfaceValue compares two interface values by identity of the boxed
// value. This distinguishes closures created from the same function literal
// (reflect.Value.Pointer would report only the code pointer).
func sameInterfaceValue(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if reflect.TypeOf(a) != reflect.TypeOf(b) {
		return false
	}
	return interfaceData(a) == interfaceData(b)
}

func interfaceData(v interface{}) unsafe.Pointer {
	return (*struct {
		typ  unsafe.Pointer
		data unsafe.Pointer
	})(unsafe.Pointer(&v)).data
}

// identityRequestState returns the token, identity snapshot, and bound HTTP
// client under one lock acquisition so a single request cannot mix credentials
// from different identity generations. Lock order is tokenMu -> identityMu ->
// transportMu, matching refreshIdentity/identify.
func (s *Session) identityRequestState() (string, IdentitySnapshot, *http.Client) {
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	s.identityMu.RLock()
	defer s.identityMu.RUnlock()
	s.transportMu.RLock()
	defer s.transportMu.RUnlock()
	return s.Token, s.identity.clone(), s.Client
}

// redactGatewayPayload returns a log-safe rendering of a gateway payload. User
// READY payloads carry auth_token, a live session credential, which must never
// be written to logs.
func (s *Session) redactGatewayPayload(raw []byte) string {
	sraw := string(raw)
	if s.Account != AccountUser {
		return sraw
	}
	dec := json.NewDecoder(strings.NewReader(sraw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return "[redacted]"
	}
	redacted, changed := redactJSONValue(v)
	if !changed {
		return sraw
	}
	out, err := json.Marshal(redacted)
	if err != nil {
		return "[redacted]"
	}
	return string(out)
}

func isSensitiveKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if strings.Contains(lk, "token") || strings.Contains(lk, "password") || strings.Contains(lk, "secret") {
		return true
	}
	switch lk {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	return false
}

func redactJSONValue(v interface{}) (interface{}, bool) {
	switch val := v.(type) {
	case map[string]interface{}:
		changed := false
		for k, child := range val {
			if isSensitiveKey(k) {
				val[k] = "[redacted]"
				changed = true
				continue
			}
			nv, c := redactJSONValue(child)
			if c {
				val[k] = nv
				changed = true
			}
		}
		return val, changed
	case []interface{}:
		changed := false
		for i, child := range val {
			nv, c := redactJSONValue(child)
			if c {
				val[i] = nv
				changed = true
			}
		}
		return val, changed
	default:
		return v, false
	}
}

// redactRequestURL hides sensitive user-session URL segments/query values from
// debug logs (for example webhook tokens).
func (s *Session) redactRequestURL(raw string) string {
	if s.Account != AccountUser {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[redacted]"
	}
	prefix := ""
	trimmed := u.Path
	if strings.HasPrefix(trimmed, "/") {
		prefix = "/"
		trimmed = trimmed[1:]
	}
	parts := strings.Split(trimmed, "/")
	pathChanged := false
	for i, seg := range parts {
		// Webhook and interaction tokens occupy the path segment two positions
		// after "webhooks"/"interactions", e.g.
		// /webhooks/{id}/{token}/messages/{id} or /interactions/{id}/{token}/callback.
		if strings.EqualFold(seg, "webhooks") || strings.EqualFold(seg, "interactions") {
			if i+2 < len(parts) && parts[i+2] != "" {
				parts[i+2] = "[redacted]"
				pathChanged = true
			}
		}
	}
	if pathChanged {
		u.Path = prefix + strings.Join(parts, "/")
		u.RawPath = ""
	}
	if u.User != nil {
		u.User = url.User("[redacted]")
	}
	q := u.Query()
	changed := false
	for k := range q {
		if isSensitiveKey(k) {
			q.Set(k, "[redacted]")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// redactRequestHeader hides user-session credential headers from debug logs.
func (s *Session) redactRequestHeader(key string, values []string) []string {
	if s.Account != AccountUser {
		return values
	}
	trimmed := strings.TrimSpace(key)
	if isSensitiveKey(trimmed) {
		return []string{"[redacted]"}
	}
	return values
}

func redactHeadersCopy(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	out := h.Clone()
	for k := range out {
		trimmed := strings.TrimSpace(k)
		if isSensitiveKey(trimmed) {
			delete(out, k)
			continue
		}
		for _, protected := range userProtectedHeaders {
			if strings.EqualFold(trimmed, protected) {
				delete(out, k)
				break
			}
		}
	}
	return out
}

func (s *Session) redactedRequestCopy(req *http.Request) *http.Request {
	cp := new(http.Request)
	*cp = *req
	cp.Header = redactHeadersCopy(req.Header)
	if req.URL != nil {
		if parsed, err := url.Parse(s.redactRequestURL(req.URL.String())); err == nil {
			cp.URL = parsed
			if req.RequestURI != "" {
				cp.RequestURI = parsed.RequestURI()
			}
		}
	}
	return cp
}

// sanitizeRESTError strips live user credentials and token-bearing URLs from
// the request/response copies retained on REST errors. Bot errors are unchanged.
func (s *Session) sanitizeRESTError(e *RESTError) *RESTError {
	if e == nil || s.Account != AccountUser {
		return e
	}
	if e.Request != nil {
		e.Request = s.redactedRequestCopy(e.Request)
	}
	if e.Response != nil {
		respCopy := *e.Response
		respCopy.Header = redactHeadersCopy(e.Response.Header)
		if e.Request != nil {
			respCopy.Request = e.Request
		} else if e.Response.Request != nil {
			respCopy.Request = s.redactedRequestCopy(e.Response.Request)
		}
		e.Response = &respCopy
	}
	return e
}

// redactTransportError hides token-bearing URLs from transport error strings
// returned to user-session callers. Bot errors are unchanged.
func (s *Session) redactTransportError(err error, req *http.Request) error {
	if err == nil || s.Account != AccountUser {
		return err
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		cp := *uerr
		cp.URL = s.redactRequestURL(uerr.URL)
		return &cp
	}
	msg := err.Error()
	if req != nil && req.URL != nil {
		raw := req.URL.String()
		redacted := s.redactRequestURL(raw)
		if raw != redacted {
			msg = strings.ReplaceAll(msg, raw, redacted)
		}
	}
	if msg != err.Error() {
		return errors.New(msg)
	}
	return err
}

func isNilIdentity(id IdentityProvider) bool {
	if id == nil {
		return true
	}
	v := reflect.ValueOf(id)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var (
	ErrIdentityRequired        = errors.New("discordgo: user session requires a client identity provider")
	ErrUserTokenRequired       = errors.New("discordgo: NewUser requires a non-empty user token")
	ErrUserTokenPrefixed       = errors.New("discordgo: NewUser expects a raw user token without Bot/Bearer prefix")
	ErrUserEndpointUnsupported = errors.New("discordgo: endpoint is not available to user accounts")
	ErrUserUnauthorized        = errors.New("discordgo: user token was unauthorized or revoked")
	ErrUserTransportMismatch   = errors.New("discordgo: user session transport must stay bound to its identity")
	ErrUserHeaderOverride      = errors.New("discordgo: user session identity headers cannot be overridden")
	ErrIdentityProxyTransport  = errors.New("discordgo: cannot apply proxy to a non-*http.Transport client transport")
)

// userUnauthorizedError wraps a RESTError so callers can match both
// ErrUserUnauthorized (via errors.Is) and *RESTError (via errors.As).
type userUnauthorizedError struct {
	*RESTError
}

func (e *userUnauthorizedError) Error() string        { return e.RESTError.Error() }
func (e *userUnauthorizedError) Unwrap() error        { return e.RESTError }
func (e *userUnauthorizedError) Is(target error) bool { return target == ErrUserUnauthorized }

// IdentitySnapshot is one immutable, coherent client identity. All REST
// headers, gateway upgrade headers, Identify properties, cookies and capability
// values in a snapshot must describe the same client. Providers must treat the
// snapshot (including nested SuperProperties values) as read-only after
// returning it; cloning is shallow for nested map/slice values.
type IdentitySnapshot struct {
	UserAgent       string
	SuperProperties map[string]interface{}
	RESTHeaders     http.Header
	GatewayHeaders  http.Header
	Cookies         []*http.Cookie
	Properties      IdentifyProperties
	Capabilities    uint64
	ClientState     *IdentifyClientState
	QoSToken        string
	QoSReasons      []string
	ProxyURL        *url.URL
}

func (s IdentitySnapshot) clone() IdentitySnapshot {
	out := s
	out.SuperProperties = make(map[string]interface{}, len(s.SuperProperties))
	for k, v := range s.SuperProperties {
		out.SuperProperties[k] = v
	}
	out.RESTHeaders = s.RESTHeaders.Clone()
	out.GatewayHeaders = s.GatewayHeaders.Clone()
	out.Cookies = make([]*http.Cookie, len(s.Cookies))
	for i, c := range s.Cookies {
		if c != nil {
			cc := *c
			out.Cookies[i] = &cc
		}
	}
	if s.ClientState != nil {
		cs := *s.ClientState
		if s.ClientState.GuildVersions != nil {
			cs.GuildVersions = make(map[string]int, len(s.ClientState.GuildVersions))
			for k, v := range s.ClientState.GuildVersions {
				cs.GuildVersions[k] = v
			}
		}
		out.ClientState = &cs
	}
	out.QoSReasons = append([]string(nil), s.QoSReasons...)
	if s.ProxyURL != nil {
		u := *s.ProxyURL
		out.ProxyURL = &u
	}
	return out
}

// SuperPropertiesHeader returns the base64 X-Super-Properties value.
func (s IdentitySnapshot) SuperPropertiesHeader() string {
	if len(s.SuperProperties) == 0 {
		return ""
	}
	raw, err := json.Marshal(s.SuperProperties)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// RESTHeaderMap returns headers for REST requests. Cookies are added separately
// by applyAuthorizationAndIdentity because they are not sent on the gateway.
func (s IdentitySnapshot) RESTHeaderMap() http.Header {
	h := s.RESTHeaders.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("User-Agent", s.UserAgent)
	if sp := s.SuperPropertiesHeader(); sp != "" {
		h.Set("X-Super-Properties", sp)
	} else {
		// Do not let a stale header-supplied value survive when the snapshot has
		// no super properties.
		h.Del("X-Super-Properties")
	}
	return h
}

// GatewayHeaderMap returns headers for the gateway WebSocket upgrade.
// It deliberately does not add login cookies.
func (s IdentitySnapshot) GatewayHeaderMap() http.Header {
	h := s.GatewayHeaders.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("User-Agent", s.UserAgent)
	return h
}

// IdentityProvider produces coherent snapshots. Refresh runs before
// reconnects/rotations; a real implementation must update all identity-bearing
// fields together.
type IdentityProvider interface {
	Snapshot() IdentitySnapshot
	Refresh() error
}

// StaticIdentity is for tests or externally managed fixed profiles.
type StaticIdentity struct {
	Identity IdentitySnapshot
}

func (s StaticIdentity) Snapshot() IdentitySnapshot { return s.Identity.clone() }
func (s StaticIdentity) Refresh() error             { return nil }

// DynamicIdentity wraps a callback that obtains a fresh snapshot.
type DynamicIdentity struct {
	mu      sync.RWMutex
	current IdentitySnapshot
	refresh func() (IdentitySnapshot, error)
}

func NewDynamicIdentity(initial IdentitySnapshot, refresh func() (IdentitySnapshot, error)) *DynamicIdentity {
	return &DynamicIdentity{current: initial.clone(), refresh: refresh}
}

func (d *DynamicIdentity) Snapshot() IdentitySnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.current.clone()
}

func (d *DynamicIdentity) Refresh() error {
	if d.refresh == nil {
		return nil
	}
	next, err := d.refresh()
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.current = next.clone()
	d.mu.Unlock()
	return nil
}

func (s *Session) currentIdentitySnapshot() IdentitySnapshot {
	s.identityMu.RLock()
	defer s.identityMu.RUnlock()
	return s.identity.clone()
}

func (s *Session) setIdentitySnapshot(snapshot IdentitySnapshot) {
	s.identityMu.Lock()
	s.identity = snapshot.clone()
	s.identityMu.Unlock()
}

// sanitizeIdentitySnapshot strips identity headers that must be derived from
// the session Token and Cookies so the snapshot cannot pin a stale credential.
// Matching is case-insensitive across all map keys, and remaining keys are
// canonicalized so case-variant duplicates cannot survive.
func sanitizeIdentitySnapshot(snapshot IdentitySnapshot) IdentitySnapshot {
	if snapshot.RESTHeaders != nil {
		snapshot.RESTHeaders = sanitizeIdentityHeaders(snapshot.RESTHeaders)
	}
	if snapshot.GatewayHeaders != nil {
		snapshot.GatewayHeaders = sanitizeIdentityHeaders(snapshot.GatewayHeaders)
	}
	return snapshot
}

func sanitizeIdentityHeaders(h http.Header) http.Header {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(http.Header, len(h))
	for _, k := range keys {
		trimmed := strings.TrimSpace(k)
		if strings.EqualFold(trimmed, "Authorization") || strings.EqualFold(trimmed, "Cookie") {
			continue
		}
		ck := http.CanonicalHeaderKey(trimmed)
		for _, v := range h[k] {
			if !sliceContains(out[ck], v) {
				out[ck] = append(out[ck], v)
			}
		}
	}
	return out
}

func sliceContains(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func (s *Session) refreshIdentity() error {
	if s.Account != AccountUser || s.Identity == nil {
		return nil
	}
	// Serialize refreshes so two concurrent reconnects cannot interleave the
	// provider refresh, transport rebind, and snapshot publication.
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	if err := s.Identity.Refresh(); err != nil {
		return err
	}
	snapshot := sanitizeIdentitySnapshot(s.Identity.Snapshot())
	// Publish the transport binding and snapshot together. Lock order is
	// wsMutex -> identityMu -> transportMu, matching heartbeat readers that
	// hold wsMutex while reading the snapshot for Op 41.
	s.wsMutex.Lock()
	defer s.wsMutex.Unlock()
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	if err := applyIdentityTransportLocked(s, snapshot); err != nil {
		return err
	}
	if s.identity.Properties.ClientHeartbeatSessionID != snapshot.Properties.ClientHeartbeatSessionID ||
		s.identity.Properties.ClientLaunchID != snapshot.Properties.ClientLaunchID {
		nowMS := time.Now().UnixNano() / int64(time.Millisecond)
		s.qosInitializedAt = nowMS
		s.lastTimeSpentSent = nowMS
	}
	s.identity = snapshot.clone()
	// Session.UserAgent is intentionally not rewritten here: it is an exported,
	// unsynchronized field. User-session REST/gateway requests use the live
	// snapshot's UserAgent instead.
	return nil
}

// identityAndDialer returns a coherent identity snapshot and bound gateway
// dialer.
func (s *Session) identityAndDialer() (IdentitySnapshot, *websocket.Dialer) {
	s.identityMu.RLock()
	defer s.identityMu.RUnlock()
	s.transportMu.RLock()
	defer s.transportMu.RUnlock()
	return s.identity.clone(), s.Dialer
}

// getToken and setToken guard Session.Token/Identify.Token because READY can
// rotate the token while REST requests and Identify read it concurrently.
func (s *Session) getToken() string {
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	return s.Token
}

func (s *Session) setToken(token string) {
	s.tokenMu.Lock()
	s.Token = token
	s.Identify.Token = token
	s.tokenMu.Unlock()
}

// Callers holding s.Client/s.Dialer directly bypass transportMu; identity
// refreshes swap those pointers atomically, so concurrent readers should use
// httpClient/wsDialer.
func (s *Session) httpClient() *http.Client {
	s.transportMu.RLock()
	defer s.transportMu.RUnlock()
	return s.Client
}

func (s *Session) wsDialer() *websocket.Dialer {
	s.transportMu.RLock()
	defer s.transportMu.RUnlock()
	return s.Dialer
}

func copyShard(shard *[2]int) *[2]int {
	if shard == nil {
		return nil
	}
	cp := *shard
	return &cp
}

func cloneIdentifyClientState(cs *IdentifyClientState) *IdentifyClientState {
	if cs == nil {
		return nil
	}
	out := *cs
	if cs.GuildVersions != nil {
		out.GuildVersions = make(map[string]int, len(cs.GuildVersions))
		for k, v := range cs.GuildVersions {
			out.GuildVersions[k] = v
		}
	}
	return &out
}

// mergeIdentifyClientState combines the snapshot's client state with the only
// value cached from READY (the API code version). Stale snapshot values are not
// replayed from cache; the snapshot always supplies the rest.
func mergeIdentifyClientState(snapshot, cached *IdentifyClientState) *IdentifyClientState {
	var out *IdentifyClientState
	if snapshot != nil {
		cs := *snapshot
		if snapshot.GuildVersions != nil {
			cs.GuildVersions = make(map[string]int, len(snapshot.GuildVersions))
			for k, v := range snapshot.GuildVersions {
				cs.GuildVersions[k] = v
			}
		}
		out = &cs
	}
	if cached != nil && cached.APICodeVersion != 0 {
		if out == nil {
			out = &IdentifyClientState{}
		}
		out.APICodeVersion = cached.APICodeVersion
	}
	return out
}

func (s *Session) applyAuthorizationAndIdentity(req *http.Request) {
	token := s.getToken()
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	req.Header.Set("User-Agent", s.UserAgent)
}

// isUserIdentityHost reports whether host is a Discord API host that may
// receive user-account credentials. CDN and other hosts must not.
func isUserIdentityHost(host string) bool {
	for _, endpoint := range []string{EndpointDiscord, EndpointAPI} {
		if u, err := url.Parse(endpoint); err == nil && u.Host != "" && strings.EqualFold(u.Host, host) {
			return true
		}
	}
	return false
}

// applyUserIdentity writes identity headers, cookies, and token from a single
// coherent request state captured by identityRequestState.
func applyUserIdentity(req *http.Request, token string, snapshot IdentitySnapshot, client *http.Client) {
	if req.URL == nil || !isUserIdentityHost(req.URL.Host) {
		return
	}
	for key, values := range snapshot.RESTHeaderMap() {
		req.Header[key] = values
	}
	// When a cookie jar is attached it sends the seeded snapshot cookies
	// automatically; adding them here too would duplicate Cookie values.
	if client == nil || client.Jar == nil {
		for _, cookie := range snapshot.Cookies {
			if cookie != nil {
				req.AddCookie(cookie)
			}
		}
	}
	// Token is applied last so it always wins over snapshot headers.
	if token != "" {
		req.Header.Set("Authorization", token)
	}
}

func applyIdentityTransport(s *Session, snapshot IdentitySnapshot) error {
	s.transportMu.Lock()
	defer s.transportMu.Unlock()
	return applyIdentityTransportBody(s, snapshot)
}

// applyIdentityTransportLocked additionally allows refreshIdentity to hold
// identityMu while publishing the transport binding and snapshot together.
// Lock order is identityMu (if held) then transportMu.
func applyIdentityTransportLocked(s *Session, snapshot IdentitySnapshot) error {
	s.transportMu.Lock()
	defer s.transportMu.Unlock()
	return applyIdentityTransportBody(s, snapshot)
}

func applyIdentityTransportBody(s *Session, snapshot IdentitySnapshot) error {
	wasBound := s.identityTransportBound

	if s.Client != nil {
		client := s.Client
		changed := false

		if snapshot.ProxyURL != nil {
			base := s.identityBaseTransport
			if !wasBound {
				base = client.Transport
			}
			var transport *http.Transport
			if base == nil {
				if defaultTransport, ok := http.DefaultTransport.(*http.Transport); ok {
					transport = defaultTransport.Clone()
				} else {
					transport = &http.Transport{}
				}
			} else if t, ok := base.(*http.Transport); ok {
				transport = t.Clone()
			} else {
				return ErrIdentityProxyTransport
			}
			if !wasBound {
				s.identityBaseTransport = base
			}
			transport.Proxy = http.ProxyURL(snapshot.ProxyURL)
			next := *client
			next.Transport = transport
			client = &next
			changed = true
		} else if wasBound {
			next := *client
			next.Transport = s.identityBaseTransport
			client = &next
			changed = true
		}

		// Replace the jar with a fresh one seeded only from this snapshot so
		// rotated or dropped cookies do not linger.
		if len(snapshot.Cookies) > 0 {
			if !s.identityJarBound {
				s.identityBaseJar = client.Jar
			}
			if jar, err := cookiejar.New(nil); err == nil {
				if u, err := url.Parse(EndpointDiscord); err == nil {
					cookies := make([]*http.Cookie, 0, len(snapshot.Cookies))
					for _, c := range snapshot.Cookies {
						if c != nil {
							cookies = append(cookies, c)
						}
					}
					jar.SetCookies(u, cookies)
				}
				next := *client
				next.Jar = jar
				client = &next
				changed = true
				s.identityJarBound = true
			}
		} else if s.identityJarBound {
			next := *client
			next.Jar = s.identityBaseJar
			client = &next
			changed = true
			s.identityJarBound = false
		}

		if changed {
			s.Client = client
		}
	}

	if s.Dialer != nil {
		if snapshot.ProxyURL != nil {
			if !wasBound {
				s.identityBaseDialer = s.Dialer
			}
			dialer := *s.Dialer
			dialer.Proxy = http.ProxyURL(snapshot.ProxyURL)
			s.Dialer = &dialer
		} else if wasBound {
			s.Dialer = s.identityBaseDialer
		}
	}

	s.identityTransportBound = snapshot.ProxyURL != nil
	return nil
}
