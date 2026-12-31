package discordgo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/ioutil"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func testIdentity() IdentitySnapshot {
	headers := http.Header{}
	headers.Set("Origin", "https://discord.com")
	headers.Set("Referer", "https://discord.com/channels/@me")
	gatewayHeaders := http.Header{}
	gatewayHeaders.Set("Sec-Ch-Ua", `"Chromium";v="120"`)
	return IdentitySnapshot{
		UserAgent:       "Mozilla/5.0 test",
		SuperProperties: map[string]interface{}{"os": "Mac OS X", "browser": "Chrome"},
		RESTHeaders:     headers,
		GatewayHeaders:  gatewayHeaders,
		Cookies:         []*http.Cookie{{Name: "session", Value: "abc", Path: "/", Domain: "discord.com"}},
		Properties: IdentifyProperties{
			OS:                "Mac OS X",
			Browser:           "Chrome",
			BrowserUserAgent:  "Mozilla/5.0 test",
			ClientBuildNumber: 12345,
		},
		Capabilities: 42,
		ClientState:  &IdentifyClientState{ReadStateVersion: 7},
		QoSToken:     "qos-token",
		QoSReasons:   []string{"foregrounded"},
	}
}

func TestNewUserValidation(t *testing.T) {
	identity := StaticIdentity{Identity: testIdentity()}

	if _, err := NewUser("Bot abc", identity); !errors.Is(err, ErrUserTokenPrefixed) {
		t.Fatalf("expected ErrUserTokenPrefixed for Bot prefix, got %v", err)
	}
	if _, err := NewUser("Bearer abc", identity); !errors.Is(err, ErrUserTokenPrefixed) {
		t.Fatalf("expected ErrUserTokenPrefixed for Bearer prefix, got %v", err)
	}
	if _, err := NewUser("abc", nil); !errors.Is(err, ErrIdentityRequired) {
		t.Fatalf("expected ErrIdentityRequired for nil identity, got %v", err)
	}

	s, err := NewUser("abc", identity)
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if s.Account != AccountUser {
		t.Fatalf("expected AccountUser, got %v", s.Account)
	}
	if s.Identify.Intents != IntentsAll {
		t.Fatalf("expected IntentsAll for user session, got %v", s.Identify.Intents)
	}
	if s.UserAgent != identity.Identity.UserAgent {
		t.Fatalf("expected user agent %q, got %q", identity.Identity.UserAgent, s.UserAgent)
	}

	bot, err := New("Bot abc")
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if bot.Account != AccountBot {
		t.Fatalf("expected AccountBot, got %v", bot.Account)
	}
	if !strings.HasPrefix(bot.UserAgent, "DiscordBot ") {
		t.Fatalf("expected default bot user agent, got %q", bot.UserAgent)
	}
}

func TestRESTIdentityHeadersAndCookies(t *testing.T) {
	snapshot := testIdentity()
	s, err := NewUser("raw-token", StaticIdentity{Identity: snapshot})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}

	var captured *http.Request
	s.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		captured = req
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       ioutil.NopCloser(bytes.NewReader([]byte(`{}`))),
			Request:    req,
		}, nil
	})

	if _, err := s.Request("GET", "https://discord.com/api/v9/test", nil); err != nil {
		t.Fatalf("Request returned error: %v", err)
	}
	if captured == nil {
		t.Fatal("request was not captured by transport")
	}

	if got := captured.Header.Get("Authorization"); got != "raw-token" {
		t.Errorf("Authorization = %q, want raw-token", got)
	}
	if got := captured.Header.Get("User-Agent"); got != snapshot.UserAgent {
		t.Errorf("User-Agent = %q, want %q", got, snapshot.UserAgent)
	}
	if got := captured.Header.Get("X-Super-Properties"); got != snapshot.SuperPropertiesHeader() {
		t.Errorf("X-Super-Properties = %q, want %q", got, snapshot.SuperPropertiesHeader())
	}
	if got := captured.Header.Get("Origin"); got != "https://discord.com" {
		t.Errorf("Origin = %q, want https://discord.com", got)
	}
	if got := captured.Header.Get("Referer"); got != "https://discord.com/channels/@me" {
		t.Errorf("Referer = %q", got)
	}
	if got := captured.Header.Get("Sec-Ch-Ua"); got != "" {
		t.Errorf("gateway-only header leaked into REST: %q", got)
	}
	cookie, err := captured.Cookie("session")
	if err != nil || cookie.Value != "abc" {
		t.Errorf("expected session cookie abc, got %v, %v", cookie, err)
	}
	if got := strings.Join(captured.Header.Values("Cookie"), "; "); strings.Count(got, "session=abc") != 1 {
		t.Errorf("expected session cookie sent exactly once, got Cookie=%q", got)
	}

	gatewayHeaders := snapshot.GatewayHeaderMap()
	if got := gatewayHeaders.Get("User-Agent"); got != snapshot.UserAgent {
		t.Errorf("gateway User-Agent = %q, want %q", got, snapshot.UserAgent)
	}
	if got := gatewayHeaders.Get("Sec-Ch-Ua"); got == "" {
		t.Error("gateway headers missing Sec-Ch-Ua")
	}
	if gatewayHeaders.Get("Cookie") != "" {
		t.Errorf("gateway headers must not include cookies, got %q", gatewayHeaders.Get("Cookie"))
	}
	if snapshot.SuperPropertiesHeader() == "" {
		t.Error("expected non-empty super properties header")
	}
}

func TestIdentityNilHeaders(t *testing.T) {
	snapshot := IdentitySnapshot{UserAgent: "nil-header-ua"}
	if got := snapshot.RESTHeaderMap().Get("User-Agent"); got != "nil-header-ua" {
		t.Errorf("RESTHeaderMap User-Agent = %q", got)
	}
	if got := snapshot.GatewayHeaderMap().Get("User-Agent"); got != "nil-header-ua" {
		t.Errorf("GatewayHeaderMap User-Agent = %q", got)
	}

	s, err := NewUser("raw-token", StaticIdentity{Identity: snapshot})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       ioutil.NopCloser(bytes.NewReader([]byte(`{}`))),
			Request:    req,
		}, nil
	})
	if _, err := s.Request("GET", "https://discord.com/api/v9/test", nil); err != nil {
		t.Fatalf("Request with nil snapshot headers returned error: %v", err)
	}
}

func TestUserProtectedHeaderOverride(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	var captured *http.Request
	s.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		captured = req
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       ioutil.NopCloser(bytes.NewReader([]byte(`{}`))),
			Request:    req,
		}, nil
	})

	for _, key := range []string{"Authorization", "User-Agent", "X-Super-Properties", "Cookie"} {
		_, err := s.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader(key, "evil"))
		if !errors.Is(err, ErrUserHeaderOverride) {
			t.Errorf("WithHeader(%q) should be rejected, got %v", key, err)
		}
	}

	if _, err := s.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader("X-Custom", "ok")); err != nil {
		t.Fatalf("non-protected header override should be allowed, got %v", err)
	}
	if captured == nil || captured.Header.Get("X-Custom") != "ok" {
		t.Errorf("expected X-Custom header passed through, got %v", captured)
	}
}

func TestUserTransportOverrideRejected(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if _, err := s.Gateway(WithClient(&http.Client{})); !errors.Is(err, ErrUserTransportMismatch) {
		t.Fatalf("expected ErrUserTransportMismatch, got %v", err)
	}
}

func TestGatewayBotUserUnsupported(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if _, err := s.GatewayBot(); !errors.Is(err, ErrUserEndpointUnsupported) {
		t.Fatalf("expected ErrUserEndpointUnsupported, got %v", err)
	}
}

func TestIdentifySerialization(t *testing.T) {
	ident := Identify{
		Token: "tok",
		Properties: IdentifyProperties{
			OS:                "Mac OS X",
			Browser:           "Chrome",
			BrowserUserAgent:  "Mozilla/5.0",
			ClientBuildNumber: 999,
		},
		Capabilities: 7,
		ClientState:  &IdentifyClientState{ReadStateVersion: 3},
		QoSToken:     "qos",
		Intents:      1,
	}
	raw, err := json.Marshal(ident)
	if err != nil {
		t.Fatalf("marshal Identify: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal Identify: %v", err)
	}
	if _, ok := m["capabilities"]; !ok {
		t.Error("missing capabilities")
	}
	if _, ok := m["client_state"]; !ok {
		t.Error("missing client_state")
	}
	if _, ok := m["qos_token"]; !ok {
		t.Error("missing qos_token")
	}
	props, ok := m["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("properties is not an object")
	}
	for _, key := range []string{"os", "browser", "browser_user_agent", "client_build_number"} {
		if _, ok := props[key]; !ok {
			t.Errorf("properties missing %q", key)
		}
	}
	for _, key := range []string{"$os", "$browser", "$device"} {
		if _, ok := props[key]; ok {
			t.Errorf("properties should not contain deprecated %q", key)
		}
	}
}

func TestGatewayCloseClassification(t *testing.T) {
	if !isNonReconnectableGatewayClose(4004) {
		t.Error("4004 should be non-reconnectable")
	}
	if isNonReconnectableGatewayClose(4000) {
		t.Error("4000 should remain reconnectable")
	}
	closeErr := parseGatewayClose(&websocket.CloseError{Code: 4004, Text: "auth"})
	if closeErr == nil || closeErr.Code != 4004 || closeErr.Text != "auth" {
		t.Fatalf("unexpected parsed close error: %v", closeErr)
	}
	if !isFatalGatewayError(closeErr) {
		t.Error("4004 should be fatal")
	}
	if isFatalGatewayError(&websocket.CloseError{Code: 4000, Text: "normal"}) {
		t.Error("4000 should not be fatal")
	}

	s := &Session{Account: AccountUser}
	s.recordGatewayClose(closeErr)
	last := s.LastGatewayClose()
	if last == nil || last.Code != 4004 {
		t.Fatalf("unexpected last gateway close: %v", last)
	}
	last.Code = 9999
	if s.LastGatewayClose().Code != 4004 {
		t.Error("LastGatewayClose must return a copy")
	}

	wrapped := s.wrapGatewayReadError(&websocket.CloseError{Code: 4004, Text: "auth"})
	if _, ok := wrapped.(*GatewayCloseError); !ok {
		t.Errorf("expected *GatewayCloseError, got %T", wrapped)
	}
}

func TestUserCloseSmoke(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
}

func TestReadyDedupeAndSupplemental(t *testing.T) {
	user := &User{ID: "u1", Username: "alice"}
	member := &Member{UserID: "u1"}
	guild := &Guild{ID: "g1", Members: []*Member{member}}
	ready := &Ready{
		Users:          []*User{user},
		Guilds:         []*Guild{guild},
		Relationships:  []*Relationship{{ID: "u1", Type: 1}},
		APICodeVersion: 2,
	}

	state := NewState()
	se := &Session{Account: AccountUser, StateEnabled: true, State: state}
	if err := state.onReady(se, ready); err != nil {
		t.Fatalf("state.onReady returned error: %v", err)
	}
	if member.User != user {
		t.Fatalf("expected deduped member.User hydrated, got %v", member.User)
	}
	if member.Mention() != "<@!u1>" {
		t.Errorf("Mention() = %q", member.Mention())
	}
	if state.relationshipMap["u1"] == nil {
		t.Error("relationship map not populated")
	}

	// Degenerate deduped member must not panic.
	bare := &Member{UserID: "u9"}
	if bare.Mention() != "<@!u9>" {
		t.Errorf("bare Mention() = %q", bare.Mention())
	}
	_ = bare.AvatarURL("64")
	_ = bare.BannerURL("64")
	_ = bare.DisplayName()

	merged := &ReadySupplemental{
		MergedMembers: json.RawMessage(`[[{"guild_id":"g1","user_id":"u2"}]]`),
	}
	if err := state.applyReadySupplemental(merged); err != nil {
		t.Fatalf("applyReadySupplemental returned error: %v", err)
	}
	found := false
	for _, m := range guild.Members {
		if m.userID() == "u2" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected merged member u2 added to guild, members=%v", len(guild.Members))
	}

	for _, eventType := range []string{"READY_SUPPLEMENTAL", "RELATIONSHIP_ADD", "MESSAGE_ACK", "SAVED_MESSAGE_CREATE"} {
		provider, ok := registeredInterfaceProviders[eventType]
		if !ok || provider == nil {
			t.Errorf("event %s is not registered for dispatch", eventType)
		}
	}
}

func TestIdentityTransportBinding(t *testing.T) {
	snapshot := testIdentity()
	proxy, err := url.Parse("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	snapshot.ProxyURL = proxy

	s, err := NewUser("raw-token", StaticIdentity{Identity: snapshot})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if s.Client.Jar == nil {
		t.Fatal("expected a cookie jar to be attached")
	}
	u, _ := url.Parse(EndpointDiscord)
	cookies := s.Client.Jar.Cookies(u)
	foundSession := false
	for _, c := range cookies {
		if c.Name == "session" && c.Value == "abc" {
			foundSession = true
		}
	}
	if !foundSession {
		t.Errorf("expected session cookie seeded into jar, got %v", cookies)
	}
	if s.Client.Transport == nil {
		t.Fatal("expected proxy transport to be configured")
	}
	if s.Dialer == nil || s.Dialer.Proxy == nil {
		t.Fatal("expected gateway dialer proxy to be configured")
	}

	cloned := snapshot.clone()
	cloned.Cookies[0].Value = "mutated"
	if snapshot.Cookies[0].Value != "abc" {
		t.Error("snapshot clone must not alias cookies")
	}
}
