package discordgo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"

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

// identityHeaderValues extracts all values for the protected headers,
// case-insensitively and including non-canonical map keys.
func identityHeaderValues(h http.Header) map[string][]string {
	out := make(map[string][]string, len(userProtectedHeaders))
	for _, key := range userProtectedHeaders {
		var vals []string
		for k, v := range h {
			if strings.EqualFold(k, key) {
				vals = append(vals, v...)
			}
		}
		out[key] = vals
	}
	return out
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
// values in a snapshot must describe the same client.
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
func sanitizeIdentitySnapshot(snapshot IdentitySnapshot) IdentitySnapshot {
	if snapshot.RESTHeaders != nil {
		h := snapshot.RESTHeaders.Clone()
		h.Del("Authorization")
		h.Del("Cookie")
		snapshot.RESTHeaders = h
	}
	if snapshot.GatewayHeaders != nil {
		h := snapshot.GatewayHeaders.Clone()
		h.Del("Authorization")
		h.Del("Cookie")
		snapshot.GatewayHeaders = h
	}
	return snapshot
}

func (s *Session) refreshIdentity() error {
	if s.Account != AccountUser || s.Identity == nil {
		return nil
	}
	if err := s.Identity.Refresh(); err != nil {
		return err
	}
	snapshot := sanitizeIdentitySnapshot(s.Identity.Snapshot())
	// Refresh must rebind transport and seeded cookies as well as headers.
	if err := applyIdentityTransport(s, snapshot); err != nil {
		return err
	}
	s.setIdentitySnapshot(snapshot)
	return nil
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

// mergeIdentifyClientState combines the snapshot's client state with values
// cached from READY, which carry the freshest versions and API code version.
func mergeIdentifyClientState(snapshot, cached *IdentifyClientState) *IdentifyClientState {
	if snapshot == nil && cached == nil {
		return nil
	}
	out := &IdentifyClientState{}
	if snapshot != nil {
		*out = *snapshot
		if snapshot.GuildVersions != nil {
			out.GuildVersions = make(map[string]int, len(snapshot.GuildVersions))
			for k, v := range snapshot.GuildVersions {
				out.GuildVersions[k] = v
			}
		}
	}
	if cached != nil {
		if cached.HighestLastMessageID != "" {
			out.HighestLastMessageID = cached.HighestLastMessageID
		}
		if cached.ReadStateVersion != 0 {
			out.ReadStateVersion = cached.ReadStateVersion
		}
		if cached.UserGuildSettingsVersion != 0 {
			out.UserGuildSettingsVersion = cached.UserGuildSettingsVersion
		}
		if cached.UserSettingsVersion != 0 {
			out.UserSettingsVersion = cached.UserSettingsVersion
		}
		if cached.PrivateChannelsVersion != "" {
			out.PrivateChannelsVersion = cached.PrivateChannelsVersion
		}
		if cached.APICodeVersion != 0 {
			out.APICodeVersion = cached.APICodeVersion
		}
		if cached.InitialGuildID != "" {
			out.InitialGuildID = cached.InitialGuildID
		}
		if len(cached.GuildVersions) > 0 {
			if out.GuildVersions == nil {
				out.GuildVersions = make(map[string]int, len(cached.GuildVersions))
			}
			for k, v := range cached.GuildVersions {
				out.GuildVersions[k] = v
			}
		}
	}
	return out
}

func (s *Session) applyAuthorizationAndIdentity(req *http.Request) {
	token := s.getToken()
	if s.Account == AccountUser {
		snapshot := s.currentIdentitySnapshot()
		for key, values := range snapshot.RESTHeaderMap() {
			req.Header[key] = values
		}
		// When a cookie jar is attached it sends the seeded snapshot cookies
		// automatically; adding them here too would duplicate Cookie values.
		client := s.httpClient()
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
		return
	}
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	req.Header.Set("User-Agent", s.UserAgent)
}

func applyIdentityTransport(s *Session, snapshot IdentitySnapshot) error {
	s.transportMu.Lock()
	defer s.transportMu.Unlock()

	wasBound := s.identityTransportBound

	if s.Client != nil {
		client := s.Client
		changed := false

		if snapshot.ProxyURL != nil {
			if !wasBound {
				s.identityBaseTransport = client.Transport
			}
			var transport *http.Transport
			if s.identityBaseTransport == nil {
				if defaultTransport, ok := http.DefaultTransport.(*http.Transport); ok {
					transport = defaultTransport.Clone()
				} else {
					transport = &http.Transport{}
				}
			} else if base, ok := s.identityBaseTransport.(*http.Transport); ok {
				transport = base.Clone()
			} else {
				return ErrIdentityProxyTransport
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
