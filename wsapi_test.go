package discordgo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func runWithTimeout(t *testing.T, d time.Duration, fn func() error) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() {
		ch <- fn()
	}()
	select {
	case err := <-ch:
		return err
	case <-time.After(d):
		t.Fatalf("timed out after %v (possible deadlock)", d)
		return nil
	}
}

func newTestUserSession(t *testing.T, wsURL string) *Session {
	t.Helper()
	s, err := NewUser("raw-token", StaticIdentity{Identity: testIdentity()})
	if err != nil {
		t.Fatalf("NewUser returned error: %v", err)
	}
	s.ShouldReconnectOnError = false
	s.gateway = wsURL
	return s
}

func newMockGatewayServer(t *testing.T, handle func(*websocket.Conn, int)) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var connNum int
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		mu.Lock()
		n := connNum
		connNum++
		mu.Unlock()
		handle(conn, n)
	}))
}

func TestOpenOp9NonResumableClearsSessionAndRetriesIdentify(t *testing.T) {
	ops := make(chan int, 4)
	srv := newMockGatewayServer(t, func(conn *websocket.Conn, n int) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var env struct {
			Op int `json:"op"`
		}
		if err := json.Unmarshal(msg, &env); err != nil {
			return
		}
		ops <- env.Op
		if n == 0 {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":9,"d":false}`))
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":0,"s":1,"t":"READY","d":{"session_id":"new-sid","resume_gateway_url":"wss://resume.example"}}`))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	s := newTestUserSession(t, wsURL)
	s.sessionID = "old-sid"
	s.resumeGatewayURL = wsURL
	atomic.StoreInt64(s.sequence, 42)

	err := runWithTimeout(t, 2*time.Second, func() error {
		return s.open(true)
	})
	if err == nil {
		t.Fatal("expected error from open() on Op 9, got nil")
	}
	if op := <-ops; op != 6 {
		t.Fatalf("expected first attempt to send Op 6 Resume, got Op %d", op)
	}
	if s.wsConn != nil {
		t.Error("expected wsConn to be nil after Op 9 error")
	}
	if s.sessionID != "" {
		t.Errorf("expected sessionID cleared, got %q", s.sessionID)
	}
	if s.resumeGatewayURL != "" {
		t.Errorf("expected resumeGatewayURL cleared, got %q", s.resumeGatewayURL)
	}
	if seq := atomic.LoadInt64(s.sequence); seq != 0 {
		t.Errorf("expected sequence cleared, got %d", seq)
	}

	err = runWithTimeout(t, 2*time.Second, func() error {
		return s.open(true)
	})
	if err != nil {
		t.Fatalf("expected retry open() to succeed, got %v", err)
	}
	defer s.Close()

	if op := <-ops; op != 2 {
		t.Fatalf("expected retry attempt to send Op 2 Identify, got Op %d", op)
	}
	if s.sessionID != "new-sid" {
		t.Errorf("expected new sessionID, got %q", s.sessionID)
	}
}

func TestOpenOp9ResumablePreservesSession(t *testing.T) {
	srv := newMockGatewayServer(t, func(conn *websocket.Conn, _ int) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":9,"d":true}`))
	})
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	s := newTestUserSession(t, wsURL)
	s.sessionID = "keep-sid"
	s.resumeGatewayURL = wsURL
	atomic.StoreInt64(s.sequence, 7)

	err := runWithTimeout(t, 2*time.Second, func() error {
		return s.open(true)
	})
	if err == nil {
		t.Fatal("expected error from open() on Op 9, got nil")
	}
	if s.wsConn != nil {
		t.Error("expected wsConn to be nil after Op 9 error")
	}
	if s.sessionID != "keep-sid" {
		t.Errorf("expected sessionID preserved, got %q", s.sessionID)
	}
	if s.resumeGatewayURL != wsURL {
		t.Errorf("expected resumeGatewayURL preserved, got %q", s.resumeGatewayURL)
	}
	if seq := atomic.LoadInt64(s.sequence); seq != 7 {
		t.Errorf("expected sequence preserved, got %d", seq)
	}
}

func TestOpenOp7ReconnectReturnsErrorWithoutDeadlock(t *testing.T) {
	srv := newMockGatewayServer(t, func(conn *websocket.Conn, _ int) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":7,"d":null}`))
	})
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	s := newTestUserSession(t, wsURL)
	s.sessionID = "keep-sid"
	s.resumeGatewayURL = wsURL
	atomic.StoreInt64(s.sequence, 5)

	err := runWithTimeout(t, 2*time.Second, func() error {
		return s.open(true)
	})
	if err == nil {
		t.Fatal("expected error from open() on Op 7, got nil")
	}
	if s.wsConn != nil {
		t.Error("expected wsConn to be nil after Op 7 error")
	}
	if s.sessionID != "keep-sid" || s.resumeGatewayURL != wsURL || atomic.LoadInt64(s.sequence) != 5 {
		t.Errorf("expected session state preserved on Op 7, got sid=%q resume=%q seq=%d",
			s.sessionID, s.resumeGatewayURL, atomic.LoadInt64(s.sequence))
	}
}

func TestOpenOp11BeforeReadyUpdatesAckWithoutDeadlock(t *testing.T) {
	sentAckCh := make(chan time.Time, 1)
	srv := newMockGatewayServer(t, func(conn *websocket.Conn, _ int) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
		sentAckCh <- time.Now().UTC()
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":11}`))
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"op":0,"s":1,"t":"READY","d":{"session_id":"ready-after-ack"}}`))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	s := newTestUserSession(t, wsURL)

	err := runWithTimeout(t, 2*time.Second, func() error {
		return s.open(false)
	})
	if err != nil {
		t.Fatalf("expected open() to succeed after Op 11 + READY, got %v", err)
	}
	defer s.Close()

	sentAck := <-sentAckCh
	s.RLock()
	gotAck := s.LastHeartbeatAck
	s.RUnlock()
	if gotAck.Before(sentAck) {
		t.Errorf("expected LastHeartbeatAck (%v) >= sentAck (%v)", gotAck, sentAck)
	}
	if s.sessionID != "ready-after-ack" {
		t.Errorf("expected READY to be processed after Op 11, got sessionID=%q", s.sessionID)
	}
}

func TestOpenUnexpectedOpBeforeHelloDoesNotDeadlock(t *testing.T) {
	cases := []struct {
		name      string
		payload   string
		clearSess bool
	}{
		{name: "op7", payload: `{"op":7,"d":null}`, clearSess: false},
		{name: "op9_non_resumable", payload: `{"op":9,"d":false}`, clearSess: true},
		{name: "op9_resumable", payload: `{"op":9,"d":true}`, clearSess: false},
		{name: "op11", payload: `{"op":11}`, clearSess: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockGatewayServer(t, func(conn *websocket.Conn, _ int) {
				_ = conn.WriteMessage(websocket.TextMessage, []byte(tc.payload))
			})
			defer srv.Close()

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
			s := newTestUserSession(t, wsURL)
			s.sessionID = "sid"
			s.resumeGatewayURL = wsURL
			atomic.StoreInt64(s.sequence, 3)

			err := runWithTimeout(t, 2*time.Second, func() error {
				return s.open(false)
			})
			if err == nil {
				t.Fatalf("expected error from open() on %s before Hello, got nil", tc.name)
			}
			if s.wsConn != nil {
				t.Error("expected wsConn to be nil after error")
			}
			if tc.clearSess {
				if s.sessionID != "" || s.resumeGatewayURL != "" || atomic.LoadInt64(s.sequence) != 0 {
					t.Errorf("expected resume state cleared, got sid=%q resume=%q seq=%d",
						s.sessionID, s.resumeGatewayURL, atomic.LoadInt64(s.sequence))
				}
			} else {
				if s.sessionID != "sid" || s.resumeGatewayURL != wsURL || atomic.LoadInt64(s.sequence) != 3 {
					t.Errorf("expected resume state preserved, got sid=%q resume=%q seq=%d",
						s.sessionID, s.resumeGatewayURL, atomic.LoadInt64(s.sequence))
				}
			}
		})
	}
}
