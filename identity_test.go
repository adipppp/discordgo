package discordgo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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
	if _, err := NewUser("", identity); !errors.Is(err, ErrUserTokenRequired) {
		t.Fatalf("expected ErrUserTokenRequired for empty token, got %v", err)
	}
	var typedNil *DynamicIdentity
	if _, err := NewUser("abc", typedNil); !errors.Is(err, ErrIdentityRequired) {
		t.Fatalf("expected ErrIdentityRequired for typed nil identity, got %v", err)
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

	for _, key := range []string{"Authorization", "User-Agent", "X-Super-Properties", "Cookie", "Origin", "Referer"} {
		_, err := s.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader(key, "evil"))
		if !errors.Is(err, ErrUserHeaderOverride) {
			t.Errorf("WithHeader(%q) should be rejected, got %v", key, err)
		}
	}

	_, err = s.Request("GET", "https://discord.com/api/v9/test", nil, func(cfg *RequestConfig) {
		cfg.Request.Header.Add("Authorization", "evil")
	})
	if !errors.Is(err, ErrUserHeaderOverride) {
		t.Errorf("Header.Add on protected header should be rejected, got %v", err)
	}
	_, err = s.Request("GET", "https://discord.com/api/v9/test", nil, func(cfg *RequestConfig) {
		cfg.Request.Header["authorization"] = []string{"evil"}
	})
	if !errors.Is(err, ErrUserHeaderOverride) {
		t.Errorf("non-canonical protected header key should be rejected, got %v", err)
	}

	_, err = s.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader("X-Custom", "ok"))
	if err != nil {
		t.Fatalf("non-protected header override should be allowed, got %v", err)
	}
	if captured == nil || captured.Header.Get("X-Custom") != "ok" {
		t.Errorf("expected X-Custom header passed through, got %v", captured)
	}

	snap := testIdentity()
	snap.RESTHeaders.Set("Sec-Ch-Ua", `"Chromium";v="120"`)
	s2, err := NewUser("raw-token", StaticIdentity{Identity: snap})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s2.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       ioutil.NopCloser(bytes.NewReader([]byte(`{}`))),
			Request:    req,
		}, nil
	})
	if _, err := s2.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader("Sec-Ch-Ua", "evil")); !errors.Is(err, ErrUserHeaderOverride) {
		t.Errorf("snapshot-supplied header override should be rejected, got %v", err)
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

	orig := &GatewayCloseError{Code: 4005, Text: "already"}
	s.recordGatewayClose(orig)
	orig.Code = 1234
	if got := s.LastGatewayClose(); got == nil || got.Code != 4005 {
		t.Errorf("recordGatewayClose must copy input, got %+v", got)
	}

	// Bot sessions must keep the raw websocket error and not record close state.
	bot := &Session{Account: AccountBot}
	botRaw := &websocket.CloseError{Code: 4004, Text: "auth"}
	if got := bot.wrapGatewayReadError(botRaw); got != botRaw {
		t.Errorf("bot wrapGatewayReadError changed error to %T", got)
	}
	if got := bot.LastGatewayClose(); got != nil {
		t.Errorf("bot wrapGatewayReadError recorded close: %+v", got)
	}

	s.clearGatewayClose()
	if got := s.LastGatewayClose(); got != nil {
		t.Errorf("clearGatewayClose left recorded close: %+v", got)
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

func TestGatewayCloseWhileSessionLocked(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatal(err)
	}
	s.Lock()
	done := make(chan error, 1)
	go func() {
		done <- s.wrapGatewayReadError(&websocket.CloseError{Code: 4004, Text: "auth"})
	}()
	var wrapped error
	select {
	case wrapped = <-done:
	case <-time.After(2 * time.Second):
		s.Unlock()
		t.Fatal("wrapGatewayReadError deadlocked while Session lock held")
	}
	s.Unlock()
	if !isFatalGatewayError(wrapped) {
		t.Errorf("expected fatal gateway close error, got %v", wrapped)
	}
	if got := s.LastGatewayClose(); got == nil || got.Code != 4004 {
		t.Errorf("LastGatewayClose = %+v", got)
	}
}

func TestRelationshipEventJSON(t *testing.T) {
	var ev RelationshipAdd
	raw := []byte(`{"id":"u7","type":1,"user":{"id":"u7","username":"dave"}}`)
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("unmarshal RelationshipAdd: %v", err)
	}
	if ev.Relationship == nil || ev.User == nil || ev.User.ID != "u7" {
		t.Fatalf("expected embedded relationship with user, got %+v", ev.Relationship)
	}
	state := NewState()
	se := &Session{Account: AccountUser, State: state}
	if err := state.OnInterface(se, &ev); err != nil {
		t.Fatalf("State.OnInterface returned error: %v", err)
	}
	rel, err := state.Relationship("u7")
	if err != nil {
		t.Fatalf("State.Relationship returned error: %v", err)
	}
	if rel.User == nil || rel.User.Username != "dave" {
		t.Errorf("expected cached relationship user dave, got %+v", rel.User)
	}
}

func TestRefreshRejectsProxyOnCustomTransport(t *testing.T) {
	proxy, err := url.Parse("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	rotated := testIdentity()
	rotated.ProxyURL = proxy
	provider := NewDynamicIdentity(testIdentity(), func() (IdentitySnapshot, error) { return rotated, nil })
	s, err := NewUser("raw-token", provider)
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("unused")
	})
	if err := s.refreshIdentity(); !errors.Is(err, ErrIdentityProxyTransport) {
		t.Errorf("expected ErrIdentityProxyTransport, got %v", err)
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
	if rel, err := state.Relationship("u1"); err != nil || rel.Type != 1 {
		t.Errorf("Relationship(u1) = %+v, %v", rel, err)
	}
	if err := state.OnInterface(se, &RelationshipUpdate{Relationship: &Relationship{ID: "u1", Type: 2}}); err != nil {
		t.Fatalf("RelationshipUpdate returned error: %v", err)
	}
	if rel, _ := state.Relationship("u1"); rel == nil || rel.Type != 2 {
		t.Errorf("expected updated relationship type 2, got %+v", rel)
	}
	if err := state.OnInterface(se, &RelationshipRemove{Relationship: &Relationship{ID: "u1"}}); err != nil {
		t.Fatalf("RelationshipRemove returned error: %v", err)
	}
	if _, err := state.Relationship("u1"); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("expected ErrStateNotFound after remove, got %v", err)
	}
	if err := state.OnInterface(se, &RelationshipAdd{Relationship: &Relationship{ID: "u5", Type: 3}}); err != nil {
		t.Fatalf("RelationshipAdd returned error: %v", err)
	}
	if rel, _ := state.Relationship("u5"); rel == nil || rel.Type != 3 {
		t.Errorf("expected added relationship type 3, got %+v", rel)
	}

	// Degenerate deduped member must not panic.
	bare := &Member{UserID: "u9"}
	if bare.Mention() != "<@!u9>" {
		t.Errorf("bare Mention() = %q", bare.Mention())
	}
	_ = bare.AvatarURL("64")
	_ = bare.BannerURL("64")
	_ = bare.DisplayName()

	updatedUser := &User{ID: "u1", Username: "alice-updated"}
	if err := state.applyReadySupplemental(&ReadySupplemental{Users: []*User{updatedUser}}); err != nil {
		t.Fatalf("applyReadySupplemental users returned error: %v", err)
	}
	if member.User != updatedUser {
		t.Errorf("supplemental user did not replace hydrated member.User: %+v", member.User)
	}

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

func TestIdentitySnapshotSanitizesProtectedHeaders(t *testing.T) {
	snapshot := testIdentity()
	snapshot.RESTHeaders.Set("Authorization", "stale-token")
	snapshot.RESTHeaders.Set("Cookie", "session=stale")
	snapshot.GatewayHeaders.Set("Authorization", "stale-token")
	snapshot.GatewayHeaders.Set("Cookie", "session=stale")

	s, err := NewUser("fresh-token", StaticIdentity{Identity: snapshot})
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
	if got := captured.Header.Get("Authorization"); got != "fresh-token" {
		t.Errorf("Authorization = %q, want fresh-token", got)
	}
	cookie, err := captured.Cookie("session")
	if err != nil || cookie.Value != "abc" {
		t.Errorf("expected snapshot cookie abc, got %v, %v", cookie, err)
	}
	stored := s.currentIdentitySnapshot()
	if stored.RESTHeaders.Get("Authorization") != "" || stored.RESTHeaders.Get("Cookie") != "" {
		t.Errorf("stored REST headers not sanitized: %v", stored.RESTHeaders)
	}
	if stored.GatewayHeaders.Get("Authorization") != "" || stored.GatewayHeaders.Get("Cookie") != "" {
		t.Errorf("stored gateway headers not sanitized: %v", stored.GatewayHeaders)
	}
	if got := s.Identify.Token; got != "fresh-token" {
		t.Errorf("Identify.Token = %q, want fresh-token", got)
	}
}

func TestUserUnauthorizedError(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Status:     "401 Unauthorized",
			Header:     make(http.Header),
			Body:       ioutil.NopCloser(strings.NewReader(`{"code":0,"message":"401: Unauthorized"}`)),
			Request:    req,
		}, nil
	})
	_, err = s.Request("GET", "https://discord.com/api/v9/test", nil)
	if !errors.Is(err, ErrUserUnauthorized) {
		t.Fatalf("expected errors.Is ErrUserUnauthorized, got %v", err)
	}
	var restErr *RESTError
	if !errors.As(err, &restErr) {
		t.Fatalf("expected errors.As *RESTError, got %T", err)
	}
	if got := restErr.Request.Header.Get("Authorization"); got != "" {
		t.Errorf("RESTError retained Authorization: %q", got)
	}
	if got := restErr.Request.Header.Get("Cookie"); got != "" {
		t.Errorf("RESTError retained Cookie: %q", got)
	}
	if got := restErr.Request.Header.Get("X-Super-Properties"); got != "" {
		t.Errorf("RESTError retained X-Super-Properties: %q", got)
	}
	if restErr.Response.Request != nil && restErr.Response.Request.Header.Get("Authorization") != "" {
		t.Errorf("RESTError response retained Authorization")
	}
}

func TestRefreshIdentityRebindsTransportAndCookies(t *testing.T) {
	proxy, err := url.Parse("http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	initial := testIdentity()
	rotated := testIdentity()
	rotated.Cookies = []*http.Cookie{{Name: "session2", Value: "rotated", Path: "/", Domain: "discord.com"}}
	rotated.ProxyURL = proxy
	rotated.SuperProperties = map[string]interface{}{"os": "Mac OS X", "browser": "Chrome", "rotated": true}

	provider := NewDynamicIdentity(initial, func() (IdentitySnapshot, error) { return rotated, nil })
	s, err := NewUser("raw-token", provider)
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	if s.Client.Transport != nil {
		t.Fatal("did not expect an identity-bound transport before refresh")
	}
	if err := s.refreshIdentity(); err != nil {
		t.Fatalf("refreshIdentity returned error: %v", err)
	}
	if s.Client.Transport == nil {
		t.Fatal("expected transport to be rebound after refresh")
	}
	if s.Dialer == nil || s.Dialer.Proxy == nil {
		t.Fatal("expected dialer proxy to be rebound after refresh")
	}
	u, _ := url.Parse(EndpointDiscord)
	jarCookies := s.Client.Jar.Cookies(u)
	foundRotated := false
	for _, c := range jarCookies {
		if c.Name == "session2" && c.Value == "rotated" {
			foundRotated = true
		}
		if c.Name == "session" {
			t.Errorf("stale cookie survived refresh: %v", c)
		}
	}
	if !foundRotated {
		t.Errorf("expected rotated cookie in jar, got %v", jarCookies)
	}
	if got := s.currentIdentitySnapshot().SuperProperties["rotated"]; got != true {
		t.Errorf("expected refreshed snapshot, got %v", got)
	}
}

func TestUserHeartbeatDefaultSendsProtocolOnly(t *testing.T) {
	received := make(chan []byte, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Upgrade(w, r, nil, 1024, 1024)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			received <- msg
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dialing test gateway: %v", err)
	}
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	listening := make(chan interface{})
	go s.heartbeat(conn, listening, 1000)

	ops := map[int]bool{}
	deadline := time.After(200 * time.Millisecond)
collect:
	for {
		select {
		case msg := <-received:
			var payload struct {
				Op int `json:"op"`
			}
			if err := json.Unmarshal(msg, &payload); err != nil {
				t.Fatalf("decoding heartbeat: %v", err)
			}
			ops[payload.Op] = true
		case <-deadline:
			break collect
		}
	}
	close(listening)
	_ = conn.Close()

	if !ops[1] {
		t.Error("expected protocol heartbeat Op 1 by default")
	}
	if ops[40] {
		t.Errorf("did not expect QoS heartbeat Op 40 by default, got ops %v", ops)
	}
}

func TestUserHeartbeatSendsProtocolAndQoS(t *testing.T) {
	received := make(chan []byte, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Upgrade(w, r, nil, 1024, 1024)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			received <- msg
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dialing test gateway: %v", err)
	}
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.ShouldSendQoSHeartbeat = true
	listening := make(chan interface{})
	go s.heartbeat(conn, listening, 1000)

	ops := map[int]bool{}
	timeout := time.After(2 * time.Second)
	for len(ops) < 2 {
		select {
		case msg := <-received:
			var payload struct {
				Op int `json:"op"`
			}
			if err := json.Unmarshal(msg, &payload); err != nil {
				t.Fatalf("decoding heartbeat: %v", err)
			}
			ops[payload.Op] = true
		case <-timeout:
			t.Fatalf("timed out waiting for heartbeats, got ops %v", ops)
		}
	}
	close(listening)
	_ = conn.Close()

	if !ops[1] {
		t.Error("expected protocol heartbeat Op 1 alongside QoS heartbeat")
	}
	if !ops[40] {
		t.Error("expected QoS heartbeat Op 40 for user session")
	}
}

func TestReadyMergedMembers(t *testing.T) {
	u3 := &User{ID: "u3", Username: "carol"}
	guild := &Guild{ID: "g2"}
	ready := &Ready{
		Users:         []*User{u3},
		Guilds:        []*Guild{guild},
		MergedMembers: json.RawMessage(`[[{"guild_id":"g2","user_id":"u3"}]]`),
	}
	state := NewState()
	se := &Session{Account: AccountUser, StateEnabled: true, State: state}
	if err := state.onReady(se, ready); err != nil {
		t.Fatalf("state.onReady returned error: %v", err)
	}
	if len(guild.Members) != 1 {
		t.Fatalf("expected merged member added, got %d", len(guild.Members))
	}
	member, err := state.Member("g2", "u3")
	if err != nil {
		t.Fatalf("state.Member returned error: %v", err)
	}
	if member.User != u3 {
		t.Errorf("expected merged member hydrated to u3, got %v", member.User)
	}
}

func TestCacheClientStateMerge(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.cacheClientStateFromReady(&Ready{APICodeVersion: 9})
	if s.Identify.ClientState == nil || s.Identify.ClientState.APICodeVersion != 9 {
		t.Fatalf("expected cached APICodeVersion 9, got %+v", s.Identify.ClientState)
	}
	merged := mergeIdentifyClientState(testIdentity().ClientState, s.Identify.ClientState)
	if merged == nil {
		t.Fatal("expected merged client state")
	}
	if merged.APICodeVersion != 9 {
		t.Errorf("merged APICodeVersion = %d, want 9", merged.APICodeVersion)
	}
	if merged.ReadStateVersion != 7 {
		t.Errorf("merged ReadStateVersion = %d, want 7", merged.ReadStateVersion)
	}
}

func TestIdentitySanitizeNonCanonicalCredentialHeaders(t *testing.T) {
	snapshot := testIdentity()
	snapshot.RESTHeaders["authorization"] = []string{"stale-token"}
	snapshot.RESTHeaders["COOKIE"] = []string{"session=stale"}
	snapshot.GatewayHeaders["authorization"] = []string{"stale-token"}
	snapshot.GatewayHeaders["cookie"] = []string{"session=stale"}

	s, err := NewUser("fresh-token", StaticIdentity{Identity: snapshot})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	stored := s.currentIdentitySnapshot()
	for _, hdrs := range []http.Header{stored.RESTHeaders, stored.GatewayHeaders} {
		for k := range hdrs {
			if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Cookie") {
				t.Errorf("credential header survived sanitize: %q", k)
			}
		}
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
	if got := captured.Header.Values("Authorization"); len(got) != 1 || got[0] != "fresh-token" {
		t.Errorf("Authorization values = %v, want [fresh-token]", got)
	}
	for k, values := range captured.Header {
		if k != "Authorization" && strings.EqualFold(k, "Authorization") {
			t.Errorf("non-canonical authorization key survived: %q", k)
		}
		if strings.EqualFold(k, "cookie") && strings.Contains(strings.Join(values, ";"), "stale") {
			t.Errorf("stale non-canonical cookie survived: %q=%v", k, values)
		}
	}
}

func TestUserHeaderGuardDeterministic(t *testing.T) {
	snapshot := testIdentity()
	// Case-variant duplicates plus stale credentials must not make the guard
	// flip between accept and reject across calls.
	snapshot.RESTHeaders["origin"] = []string{"https://discord.com"}
	snapshot.RESTHeaders["authorization"] = []string{"stale-token"}
	snapshot.RESTHeaders["cookie"] = []string{"session=stale"}

	s, err := NewUser("fresh-token", StaticIdentity{Identity: snapshot})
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
	for i := 0; i < 100; i++ {
		if _, err := s.Request("GET", "https://discord.com/api/v9/test", nil); err != nil {
			t.Fatalf("iteration %d: legitimate request rejected: %v", i, err)
		}
	}
	if _, err := s.Request("GET", "https://discord.com/api/v9/test", nil, WithHeader("Origin", "https://evil")); !errors.Is(err, ErrUserHeaderOverride) {
		t.Errorf("expected protected header override rejection, got %v", err)
	}
}

func TestIdentifyDoesNotPolluteReadyClientState(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.cacheClientStateFromReady(&Ready{APICodeVersion: 9})

	snapshot := testIdentity()
	snapshot.ClientState = &IdentifyClientState{ReadStateVersion: 11, APICodeVersion: 1}

	s.tokenMu.Lock()
	ident := s.prepareIdentifyLocked("raw-token", snapshot)
	s.tokenMu.Unlock()

	if ident.ClientState == nil || ident.ClientState.ReadStateVersion != 11 {
		t.Fatalf("expected refreshed ReadStateVersion 11 in packet, got %+v", ident.ClientState)
	}
	if ident.ClientState.APICodeVersion != 9 {
		t.Errorf("expected READY-cached APICodeVersion 9 in packet, got %d", ident.ClientState.APICodeVersion)
	}
	if s.Identify.ClientState == nil || s.Identify.ClientState.ReadStateVersion != 0 {
		t.Errorf("identify polluted READY cache with snapshot state: %+v", s.Identify.ClientState)
	}
	if s.Identify.ClientState == nil || s.Identify.ClientState.APICodeVersion != 9 {
		t.Errorf("READY cache APICodeVersion lost: %+v", s.Identify.ClientState)
	}
}

func TestMemberEventsDedupeNilUser(t *testing.T) {
	st := NewState()
	st.TrackMembers = true
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.GuildAdd(&Guild{ID: "g1"}); err != nil {
		t.Fatalf("GuildAdd returned error: %v", err)
	}

	upd := &GuildMemberUpdate{Member: &Member{GuildID: "g1", UserID: "u1", Nick: "nick"}}
	if err := st.OnInterface(se, upd); err != nil {
		t.Fatalf("GuildMemberUpdate with nil User: %v", err)
	}
	m, err := st.Member("g1", "u1")
	if err != nil || m.Nick != "nick" {
		t.Fatalf("expected cached member u1 with nick, got %+v, %v", m, err)
	}

	rem := &GuildMemberRemove{Member: &Member{GuildID: "g1", UserID: "u1"}}
	if err := st.OnInterface(se, rem); err != nil {
		t.Fatalf("GuildMemberRemove with nil User: %v", err)
	}
	if _, err := st.Member("g1", "u1"); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("expected member removed, got %v", err)
	}

	pres := &PresenceUpdate{Presence: Presence{Status: StatusOnline}, GuildID: "g1"}
	if err := st.OnInterface(se, pres); err != nil {
		t.Fatalf("PresenceUpdate with nil User: %v", err)
	}
}

func TestRelationshipReturnsCopy(t *testing.T) {
	st := NewState()
	if err := st.relationshipAdd(&RelationshipAdd{Relationship: &Relationship{
		ID:   "u1",
		Type: 1,
		User: &User{ID: "u1", Username: "orig"},
	}}); err != nil {
		t.Fatalf("relationshipAdd returned error: %v", err)
	}
	rel, err := st.Relationship("u1")
	if err != nil {
		t.Fatalf("Relationship returned error: %v", err)
	}
	rel.Type = 99
	rel.User.Username = "mutated"
	again, err := st.Relationship("u1")
	if err != nil {
		t.Fatalf("Relationship returned error: %v", err)
	}
	if again.Type != 1 {
		t.Errorf("caller mutation leaked into cached relationship: %d", again.Type)
	}
	if again.User == nil || again.User.Username != "orig" {
		t.Errorf("caller mutation leaked into cached relationship user: %+v", again.User)
	}
}

func TestPresenceDedupedNilUser(t *testing.T) {
	st := NewState()
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.GuildAdd(&Guild{ID: "g1"}); err != nil {
		t.Fatalf("GuildAdd returned error: %v", err)
	}
	if err := st.PresenceAdd("g1", &Presence{UserID: "u1", Status: StatusOnline}); err != nil {
		t.Fatalf("PresenceAdd deduped returned error: %v", err)
	}
	p, err := st.Presence("g1", "u1")
	if err != nil || p.Status != StatusOnline {
		t.Fatalf("Presence(u1) = %+v, %v", p, err)
	}
	if err := st.PresenceRemove("g1", &Presence{UserID: "u1"}); err != nil {
		t.Fatalf("PresenceRemove deduped returned error: %v", err)
	}
	if _, err := st.Presence("g1", "u1"); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("expected presence removed, got %v", err)
	}

	// PresenceUpdate event with a nil User and presence tracking enabled must
	// not panic on deduped payloads.
	st.TrackPresences = true
	if err := st.OnInterface(se, &PresenceUpdate{Presence: Presence{Status: StatusOnline}, GuildID: "g1"}); err != nil {
		t.Fatalf("PresenceUpdate nil User returned error: %v", err)
	}

	if _, err := st.Presence("g1", ""); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("Presence with empty id = %v, want ErrStateNotFound", err)
	}
	if err := st.PresenceRemove("g1", &Presence{}); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("PresenceRemove with empty id = %v, want ErrStateNotFound", err)
	}
}

func TestMemberUpdatePreservesHydratedUser(t *testing.T) {
	st := NewState()
	st.TrackMembers = true
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.GuildAdd(&Guild{ID: "g1"}); err != nil {
		t.Fatalf("GuildAdd returned error: %v", err)
	}
	if err := st.MemberAdd(&Member{GuildID: "g1", User: &User{ID: "u1", Username: "dave"}, UserID: "u1"}); err != nil {
		t.Fatalf("MemberAdd returned error: %v", err)
	}
	if err := st.OnInterface(se, &GuildMemberUpdate{Member: &Member{GuildID: "g1", UserID: "u1", Nick: "newnick"}}); err != nil {
		t.Fatalf("GuildMemberUpdate returned error: %v", err)
	}
	m, err := st.Member("g1", "u1")
	if err != nil {
		t.Fatalf("Member returned error: %v", err)
	}
	if m.Nick != "newnick" {
		t.Errorf("expected nick newnick, got %q", m.Nick)
	}
	if m.User == nil || m.User.Username != "dave" {
		t.Errorf("deduped member update erased hydrated user: %+v", m.User)
	}
}

func TestCreateMemberMapSkipsNilMembers(t *testing.T) {
	st := NewState()
	if err := st.GuildAdd(&Guild{ID: "g1", Members: []*Member{
		nil,
		{User: &User{ID: "u1"}},
		{},
	}}); err != nil {
		t.Fatalf("GuildAdd with nil/empty members returned error: %v", err)
	}
	if _, err := st.Member("g1", "u1"); err != nil {
		t.Errorf("expected member u1, got %v", err)
	}
	var nilMember *Member
	if nilMember.userID() != "" {
		t.Errorf("nil Member.userID() = %q", nilMember.userID())
	}
	if err := st.MemberRemove(nil); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("MemberRemove(nil) = %v, want ErrStateNotFound", err)
	}
}

func TestReadySupplementalHydratesUsers(t *testing.T) {
	u := &User{ID: "u9", Username: "eve"}
	guild := &Guild{ID: "g9"}
	st := NewState()
	st.Guilds = []*Guild{guild}
	st.Users = []*User{u}
	rs := &ReadySupplemental{
		Users:         []*User{u},
		MergedMembers: json.RawMessage(`[[{"guild_id":"g9","user_id":"u9","nick":"n9"}]]`),
	}
	if err := st.applyReadySupplemental(rs); err != nil {
		t.Fatalf("applyReadySupplemental returned error: %v", err)
	}
	m, err := st.Member("g9", "u9")
	if err != nil {
		t.Fatalf("Member returned error: %v", err)
	}
	if m.Nick != "n9" {
		t.Errorf("expected nick n9, got %q", m.Nick)
	}
	if m.User == nil || m.User.Username != "eve" {
		t.Errorf("supplemental member not hydrated: %+v", m.User)
	}
	found := false
	for _, su := range st.Users {
		if su != nil && su.ID == "u9" {
			found = true
		}
	}
	if !found {
		t.Errorf("supplemental user not merged into State.Users")
	}
}

func TestMergedMembersPartialDoesNotClearFlags(t *testing.T) {
	guild := &Guild{ID: "g1", Members: []*Member{
		{GuildID: "g1", UserID: "u1", Deaf: true, Mute: true, Pending: true},
	}}
	st := NewState()
	st.Guilds = []*Guild{guild}
	rs := &ReadySupplemental{
		MergedMembers: json.RawMessage(`[[{"guild_id":"g1","user_id":"u1","nick":"n1"}]]`),
	}
	if err := st.applyReadySupplemental(rs); err != nil {
		t.Fatalf("applyReadySupplemental returned error: %v", err)
	}
	m, err := st.Member("g1", "u1")
	if err != nil {
		t.Fatalf("Member returned error: %v", err)
	}
	if !m.Deaf || !m.Mute || !m.Pending {
		t.Errorf("partial merged member cleared boolean flags: %+v", m)
	}
	if m.Nick != "n1" {
		t.Errorf("expected nick n1, got %q", m.Nick)
	}

	rs2 := &ReadySupplemental{
		MergedMembers: json.RawMessage(`[[{"guild_id":"g1","user_id":"u1","mute":false}]]`),
	}
	if err := st.applyReadySupplemental(rs2); err != nil {
		t.Fatalf("applyReadySupplemental returned error: %v", err)
	}
	m, err = st.Member("g1", "u1")
	if err != nil {
		t.Fatalf("Member returned error: %v", err)
	}
	if m.Mute {
		t.Errorf("explicit mute=false was not applied")
	}
	if !m.Deaf || !m.Pending {
		t.Errorf("unrelated boolean flags cleared: %+v", m)
	}
}

func TestRequestOptionClientMutationRejected(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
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
	evil := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("evil transport")
	})
	_, err = s.Request("GET", "https://discord.com/api/v9/test", nil, func(cfg *RequestConfig) {
		cfg.Client.Transport = evil
	})
	if !errors.Is(err, ErrUserTransportMismatch) {
		t.Errorf("expected ErrUserTransportMismatch on in-place transport mutation, got %v", err)
	}
	if sameInterfaceValue(s.Client.Transport, evil) {
		t.Errorf("request option mutated the session client transport")
	}
}

func TestRESTHeaderMapDropsStaleSuperProperties(t *testing.T) {
	snapshot := IdentitySnapshot{
		UserAgent:   "ua",
		RESTHeaders: http.Header{"X-Super-Properties": []string{"stale"}},
	}
	s, err := NewUser("raw-token", StaticIdentity{Identity: snapshot})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	defer s.Close()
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
	if got := captured.Header.Get("X-Super-Properties"); got != "" {
		t.Errorf("stale X-Super-Properties leaked: %q", got)
	}
}

func TestSameInterfaceValueDistinguishesClosures(t *testing.T) {
	mk := func(tag string) interface{} {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New(tag)
		})
	}
	a, b := mk("a"), mk("b")
	if sameInterfaceValue(a, b) {
		t.Error("distinct closures reported equal")
	}
	if !sameInterfaceValue(a, a) {
		t.Error("same interface value reported different")
	}
	if sameInterfaceValue(a, nil) || !sameInterfaceValue(nil, nil) {
		t.Error("nil handling incorrect")
	}
}

func TestRedactGatewayPayload(t *testing.T) {
	payload := []byte(`{"type":"READY","auth_token":"live-secret","v":9}`)
	user := &Session{Account: AccountUser}
	got := user.redactGatewayPayload(payload)
	if strings.Contains(got, "live-secret") {
		t.Errorf("user payload not redacted: %s", got)
	}
	if !strings.Contains(got, `"[redacted]"`) {
		t.Errorf("redaction marker missing: %s", got)
	}

	bot := &Session{Account: AccountBot}
	if got := bot.redactGatewayPayload(payload); got != string(payload) {
		t.Errorf("bot payload changed: %s", got)
	}

	plain := []byte(`{"type":"MESSAGE_CREATE","content":"hello"}`)
	if got := user.redactGatewayPayload(plain); got != string(plain) {
		t.Errorf("payload without auth_token changed: %s", got)
	}

	escaped := []byte(`{"auth\u005ftoken":"live-secret","nested":{"Auth_Token":"live-secret"}}`)
	if got := user.redactGatewayPayload(escaped); strings.Contains(got, "live-secret") {
		t.Errorf("escaped/nested token not redacted: %s", got)
	}

	tokenKey := []byte(`{"token":"voice-secret","user":{"token":"user-secret"}}`)
	if got := user.redactGatewayPayload(tokenKey); strings.Contains(got, "secret") {
		t.Errorf("token keys not redacted: %s", got)
	}
	extraKeys := []byte(`{"auth":{"access_token":"live-a","refresh_token":"live-b"},"authorization":"live-c","password":"live-d"}`)
	if got := user.redactGatewayPayload(extraKeys); strings.Contains(got, "live-") {
		t.Errorf("credential keys not redacted: %s", got)
	}
	if got := user.redactGatewayPayload([]byte("not-json-live")); got != "[redacted]" {
		t.Errorf("non-JSON payload should fail closed, got %s", got)
	}

	if got := user.redactRequestHeader("Set-Cookie", []string{"session=live"}); len(got) != 1 || got[0] != "[redacted]" {
		t.Errorf("user Set-Cookie header not redacted: %v", got)
	}

	if got := user.redactRequestHeader("Authorization", []string{"Bearer live-secret"}); len(got) != 1 || got[0] != "[redacted]" {
		t.Errorf("user Authorization header not redacted: %v", got)
	}
	if got := user.redactRequestHeader("Cookie", []string{"session=live"}); len(got) != 1 || got[0] != "[redacted]" {
		t.Errorf("user Cookie header not redacted: %v", got)
	}
	if got := bot.redactRequestHeader("Authorization", []string{"Bot x"}); len(got) != 1 || got[0] != "Bot x" {
		t.Errorf("bot Authorization header changed: %v", got)
	}

	webhookURL := "https://discord.com/api/v9/webhooks/123/secret-hook-token"
	if got := user.redactRequestURL(webhookURL); strings.Contains(got, "secret-hook-token") {
		t.Errorf("webhook token not redacted from URL: %s", got)
	}
	webhookMsgURL := "https://discord.com/api/v9/webhooks/123/secret-hook-token/messages/456"
	if got := user.redactRequestURL(webhookMsgURL); strings.Contains(got, "secret-hook-token") {
		t.Errorf("webhook token in message URL not redacted: %s", got)
	}
	interactionURL := "https://discord.com/api/v9/interactions/123/secret-interaction-token/callback"
	if got := user.redactRequestURL(interactionURL); strings.Contains(got, "secret-interaction-token") {
		t.Errorf("interaction token not redacted from URL: %s", got)
	}
	if got := user.redactRequestURL("https://discord.com/api/v9/users/@me?token=secret-query"); strings.Contains(got, "secret-query") {
		t.Errorf("query token not redacted from URL: %s", got)
	}
	if got := user.redactRequestURL("https://discord.com/api/v9/users/@me?access_token=secret-query"); strings.Contains(got, "secret-query") {
		t.Errorf("query access_token not redacted from URL: %s", got)
	}

	cdnReq, _ := http.NewRequest("GET", "https://cdn.discordapp.com/avatars/1/2.png", nil)
	applyUserIdentity(cdnReq, "live-secret", testIdentity(), nil)
	if got := cdnReq.Header.Get("Authorization"); got != "" {
		t.Errorf("user token sent to CDN: %q", got)
	}
	if got := cdnReq.Header.Get("X-Super-Properties"); got != "" {
		t.Errorf("identity headers sent to CDN: %q", got)
	}
	apiReq, _ := http.NewRequest("GET", "https://discord.com/api/v9/users/@me", nil)
	applyUserIdentity(apiReq, "live-secret", testIdentity(), nil)
	if got := apiReq.Header.Get("Authorization"); got != "live-secret" {
		t.Errorf("user token missing on API request: %q", got)
	}
}

func TestRESTErrorsRedactUserCredentials(t *testing.T) {
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	req, _ := http.NewRequest("POST", "https://discord.com/api/v9/webhooks/123/secret-hook-token/messages/456", nil)
	req.Header.Set("Authorization", "raw-token")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("X-Super-Properties", "secret-props")
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Status:     "500 Internal Server Error",
		Header:     http.Header{"Set-Cookie": []string{"session=abc"}},
		Request:    req,
	}
	restErr := s.sanitizeRESTError(newRestError(req, resp, []byte(`{}`)))
	if got := restErr.Request.Header.Get("Authorization"); got != "" {
		t.Errorf("RESTError retained Authorization: %q", got)
	}
	if got := restErr.Request.Header.Get("Cookie"); got != "" {
		t.Errorf("RESTError retained Cookie: %q", got)
	}
	if strings.Contains(restErr.Request.URL.String(), "secret-hook-token") {
		t.Errorf("RESTError request URL leaked token: %s", restErr.Request.URL)
	}
	if restErr.Response.Request == nil || restErr.Response.Request.Header.Get("Authorization") != "" {
		t.Errorf("RESTError response retained request credentials")
	}
	if got := restErr.Response.Header.Get("Set-Cookie"); got != "" {
		t.Errorf("RESTError response retained Set-Cookie: %q", got)
	}

	uerr := &url.Error{Op: "Post", URL: req.URL.String(), Err: errors.New("timeout")}
	redactedErr := s.redactTransportError(uerr, req)
	var gotURLErr *url.Error
	if !errors.As(redactedErr, &gotURLErr) {
		t.Fatalf("expected *url.Error, got %T", redactedErr)
	}
	if strings.Contains(gotURLErr.Error(), "secret-hook-token") || strings.Contains(gotURLErr.URL, "secret-hook-token") {
		t.Errorf("transport error leaked token: %v", gotURLErr)
	}

	bot := &Session{Account: AccountBot}
	botReq, _ := http.NewRequest("GET", "https://discord.com/api/v9/webhooks/123/secret-bot-token", nil)
	botReq.Header.Set("Authorization", "Bot bot-token")
	botErr := bot.sanitizeRESTError(newRestError(botReq, &http.Response{
		StatusCode: http.StatusInternalServerError,
		Status:     "500 Internal Server Error",
		Header:     http.Header{"Set-Cookie": []string{"session=bot"}},
		Request:    botReq,
	}, nil))
	if botErr.Request.Header.Get("Authorization") != "Bot bot-token" || !strings.Contains(botErr.Request.URL.String(), "secret-bot-token") {
		t.Errorf("bot RESTError changed: %+v", botErr.Request)
	}
	if botErr.Response.Header.Get("Set-Cookie") != "session=bot" {
		t.Errorf("bot response headers changed: %v", botErr.Response.Header)
	}
}

func TestReadyAndGuildNilElementsSafe(t *testing.T) {
	st := NewState()
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.onReady(se, &Ready{Guilds: []*Guild{nil, {ID: "g1", Channels: []*Channel{nil}, Members: []*Member{nil}}}}); err != nil {
		t.Fatalf("onReady with nil guild returned error: %v", err)
	}
	if len(st.Guilds) != 1 || st.Guilds[0] == nil {
		t.Fatalf("nil guild retained after READY: %+v", st.Guilds)
	}
	if len(st.Guilds[0].Channels) != 0 || len(st.Guilds[0].Members) != 0 {
		t.Errorf("nil guild elements retained after READY")
	}

	st2 := NewState()
	g1 := &Guild{ID: "g1"}
	g2 := &Guild{ID: "g2"}
	se2 := &Session{Account: AccountUser, StateEnabled: true, State: st2}
	ready := &Ready{
		Guilds:        []*Guild{nil, g1, g2},
		MergedMembers: json.RawMessage(`[[],[{"guild_id":"g1","user_id":"u1"}],[{"guild_id":"g2","user_id":"u2"}]]`),
	}
	if err := st2.onReady(se2, ready); err != nil {
		t.Fatalf("onReady merged alignment returned error: %v", err)
	}
	if len(ready.Guilds) != 2 {
		t.Fatalf("expected nil guild filtered after merge, got %d", len(ready.Guilds))
	}
	if _, err := st2.Member("g1", "u1"); err != nil {
		t.Errorf("merged member misaligned for g1: %v", err)
	}
	if _, err := st2.Member("g2", "u2"); err != nil {
		t.Errorf("merged member misaligned for g2: %v", err)
	}
	if _, err := st2.Member("g2", "u1"); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("g1 member leaked into g2")
	}
	setGuildIds(nil)
	setGuildIds(&Guild{
		Channels:    []*Channel{nil},
		Members:     []*Member{nil},
		VoiceStates: []*VoiceState{nil},
	})
	if err := st.GuildAdd(nil); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("GuildAdd(nil) = %v, want ErrStateNotFound", err)
	}
	if err := st.GuildRemove(nil); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("GuildRemove(nil) = %v, want ErrStateNotFound", err)
	}
	if err := st.GuildAdd(&Guild{
		ID:       "g2",
		Channels: []*Channel{nil},
		Threads:  []*Channel{nil},
		Members:  []*Member{nil},
		Roles:    []*Role{nil},
	}); err != nil {
		t.Errorf("GuildAdd with nil elements returned error: %v", err)
	}
	g2, err := st.Guild("g2")
	if err != nil {
		t.Fatalf("Guild(g2) returned error: %v", err)
	}
	if len(g2.Channels) != 0 || len(g2.Threads) != 0 || len(g2.Members) != 0 || len(g2.Roles) != 0 {
		t.Errorf("nil guild elements retained after GuildAdd")
	}
	if err := st.ThreadListSync(&ThreadListSync{
		GuildID: "g2",
		Threads: []*Channel{nil, {ID: "t1"}},
		Members: []*ThreadMember{nil},
	}); err != nil {
		t.Errorf("ThreadListSync returned error: %v", err)
	}
}

func TestReadyEventDoesNotExposeAuthToken(t *testing.T) {
	s := &Session{Account: AccountUser}
	var gotToken string
	s.AddHandler(func(s *Session, r *Ready) {
		gotToken = r.AuthToken
	})
	s.handleEvent("READY", &Ready{AuthToken: "live-token", SessionID: "sid"})
	if gotToken != "" {
		t.Errorf("READY handler received AuthToken: %q", gotToken)
	}
	if s.getToken() != "live-token" {
		t.Errorf("internal token rotation lost, got %q", s.getToken())
	}

	st := NewState()
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.onReady(se, &Ready{AuthToken: "live-token"}); err != nil {
		t.Fatalf("onReady returned error: %v", err)
	}
	if st.Ready.AuthToken != "" {
		t.Errorf("State.Ready retained AuthToken")
	}
}

func TestGuildMembersChunkSkipsNilMember(t *testing.T) {
	st := NewState()
	st.TrackMembers = true
	se := &Session{Account: AccountUser, StateEnabled: true, State: st}
	if err := st.GuildAdd(&Guild{ID: "g1"}); err != nil {
		t.Fatalf("GuildAdd returned error: %v", err)
	}
	chunk := &GuildMembersChunk{
		GuildID: "g1",
		Members: []*Member{nil, {GuildID: "g1", UserID: "u1"}},
	}
	if err := st.OnInterface(se, chunk); err != nil {
		t.Fatalf("GuildMembersChunk with nil member returned error: %v", err)
	}
	if _, err := st.Member("g1", "u1"); err != nil {
		t.Errorf("expected member u1 after chunk, got %v", err)
	}
}

func TestDedupeUserIDFallback(t *testing.T) {
	if got := (&Member{User: &User{}, UserID: "u1"}).userID(); got != "u1" {
		t.Errorf("Member.userID fallback = %q, want u1", got)
	}
	if got := (&Presence{User: &User{}, UserID: "u2"}).userID(); got != "u2" {
		t.Errorf("Presence.userID fallback = %q, want u2", got)
	}
}

func TestReadyResetsRelationships(t *testing.T) {
	st := NewState()
	se := &Session{Account: AccountUser, StateEnabled: false, State: st}
	if err := st.onReady(se, &Ready{Relationships: []*Relationship{{ID: "u1", Type: 1}}}); err != nil {
		t.Fatalf("first onReady: %v", err)
	}
	if _, err := st.Relationship("u1"); err != nil {
		t.Fatalf("expected relationship after first READY: %v", err)
	}
	if err := st.onReady(se, &Ready{}); err != nil {
		t.Fatalf("second onReady: %v", err)
	}
	if _, err := st.Relationship("u1"); !errors.Is(err, ErrStateNotFound) {
		t.Errorf("stale relationship survived new READY: %v", err)
	}
}
