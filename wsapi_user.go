package discordgo

import (
	"errors"
	"fmt"

	"github.com/gorilla/websocket"
)

// GatewayCloseError is a typed close error. Unlike the raw websocket error it
// is safe to inspect after reconnect loops return.
type GatewayCloseError struct {
	Code int
	Text string
}

func (e *GatewayCloseError) Error() string {
	return fmt.Sprintf("discord gateway close %d: %s", e.Code, e.Text)
}

// Discord close codes that must not be retried.
// 4004 authentication failed, 4005 already authenticated, 4010-4014
// sharding/API/intent rejections.
func isNonReconnectableGatewayClose(code int) bool {
	switch code {
	case 4004, 4005, 4010, 4011, 4012, 4013, 4014:
		return true
	}
	return false
}

func parseGatewayClose(err error) *GatewayCloseError {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return &GatewayCloseError{Code: closeErr.Code, Text: closeErr.Text}
	}
	var gatewayErr *GatewayCloseError
	if errors.As(err, &gatewayErr) {
		return gatewayErr
	}
	return nil
}

func isFatalGatewayError(err error) bool {
	if closeErr := parseGatewayClose(err); closeErr != nil {
		return isNonReconnectableGatewayClose(closeErr.Code)
	}
	return false
}

func (s *Session) wrapGatewayReadError(err error) error {
	if s.Account != AccountUser {
		return err
	}
	if closeErr := parseGatewayClose(err); closeErr != nil {
		s.recordGatewayClose(closeErr)
		if isNonReconnectableGatewayClose(closeErr.Code) {
			return closeErr
		}
	}
	return err
}

func (s *Session) recordGatewayClose(closeErr *GatewayCloseError) {
	copy := *closeErr
	s.gatewayCloseMu.Lock()
	s.lastGatewayClose = &copy
	s.gatewayCloseMu.Unlock()
}

func (s *Session) clearGatewayClose() {
	s.gatewayCloseMu.Lock()
	s.lastGatewayClose = nil
	s.gatewayCloseMu.Unlock()
}

// LastGatewayClose returns the last close frame observed, if any.
func (s *Session) LastGatewayClose() *GatewayCloseError {
	s.gatewayCloseMu.RLock()
	defer s.gatewayCloseMu.RUnlock()
	if s.lastGatewayClose == nil {
		return nil
	}
	copy := *s.lastGatewayClose
	return &copy
}

func (s *Session) closeForReconnect() {
	if s.Account == AccountUser {
		// Preserve user session resumability; 1000/1001 invalidate it.
		_ = s.CloseWithCode(4000)
		return
	}
	_ = s.CloseWithCode(websocket.CloseServiceRestart)
}

// Opcode 40 QoS Heartbeat shape from Discord client docs.
type qosHeartbeatOp struct {
	Op   int              `json:"op"`
	Data qosHeartbeatData `json:"d"`
}

type qosHeartbeatData struct {
	Seq *int64     `json:"seq,omitempty"`
	QoS qosPayload `json:"qos"`
}

type qosPayload struct {
	Ver     int      `json:"ver"`
	Active  bool     `json:"active"`
	Reasons []string `json:"reasons"`
}

// Opcode 41 Update Time Spent Session ID shape from Discord client docs.
type updateTimeSpentOp struct {
	Op   int                 `json:"op"`
	Data updateTimeSpentData `json:"d"`
}

type updateTimeSpentData struct {
	InitializationTimestamp int64  `json:"initialization_timestamp"`
	SessionID               string `json:"session_id"`
	ClientLaunchID          string `json:"client_launch_id"`
}
