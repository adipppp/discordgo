package discordgo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sync"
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
}

var (
	ErrIdentityRequired        = errors.New("discordgo: user session requires a client identity provider")
	ErrUserTokenPrefixed       = errors.New("discordgo: NewUser expects a raw user token without Bot/Bearer prefix")
	ErrUserEndpointUnsupported = errors.New("discordgo: endpoint is not available to user accounts")
	ErrUserUnauthorized        = errors.New("discordgo: user token was unauthorized or revoked")
	ErrUserTransportMismatch   = errors.New("discordgo: user session transport must stay bound to its identity")
	ErrUserHeaderOverride      = errors.New("discordgo: user session identity headers cannot be overridden")
	ErrGatewayAuthFailed       = errors.New("discordgo: gateway authentication failed")
)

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

func (s *Session) refreshIdentity() error {
	if s.Account != AccountUser || s.Identity == nil {
		return nil
	}
	if err := s.Identity.Refresh(); err != nil {
		return err
	}
	s.setIdentitySnapshot(s.Identity.Snapshot())
	return nil
}

func (s *Session) applyAuthorizationAndIdentity(req *http.Request) {
	if s.Token != "" {
		req.Header.Set("Authorization", s.Token)
	}
	if s.Account == AccountUser {
		snapshot := s.currentIdentitySnapshot()
		for key, values := range snapshot.RESTHeaderMap() {
			req.Header[key] = values
		}
		// When a cookie jar is attached it sends the seeded snapshot cookies
		// automatically; adding them here too would duplicate Cookie values.
		if s.Client == nil || s.Client.Jar == nil {
			for _, cookie := range snapshot.Cookies {
				if cookie != nil {
					req.AddCookie(cookie)
				}
			}
		}
		return
	}
	req.Header.Set("User-Agent", s.UserAgent)
}

func applyIdentityTransport(s *Session, snapshot IdentitySnapshot) {
	if s.Client != nil {
		if snapshot.ProxyURL != nil {
			var transport *http.Transport
			if defaultTransport, ok := http.DefaultTransport.(*http.Transport); ok {
				transport = defaultTransport.Clone()
			} else {
				transport = &http.Transport{}
			}
			transport.Proxy = http.ProxyURL(snapshot.ProxyURL)
			s.Client.Transport = transport
		}
		if len(snapshot.Cookies) > 0 && s.Client.Jar == nil {
			if jar, err := cookiejar.New(nil); err == nil {
				s.Client.Jar = jar
			}
		}
		if s.Client.Jar != nil {
			if u, err := url.Parse(EndpointDiscord); err == nil {
				cookies := make([]*http.Cookie, 0, len(snapshot.Cookies))
				for _, c := range snapshot.Cookies {
					if c != nil {
						cookies = append(cookies, c)
					}
				}
				s.Client.Jar.SetCookies(u, cookies)
			}
		}
	}
	if snapshot.ProxyURL != nil && s.Dialer != nil {
		dialer := *s.Dialer
		dialer.Proxy = http.ProxyURL(snapshot.ProxyURL)
		s.Dialer = &dialer
	}
}
