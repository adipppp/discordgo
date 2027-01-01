// Discordgo - Discord bindings for Go
// Available at https://github.com/bwmarrin/discordgo

// Copyright 2015-2016 Bruce Marriner <bruce@sqls.net>.  All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// This file contains high level helper functions and easy entry points for the
// entire discordgo package.  These functions are being developed and are very
// experimental at this point.  They will most likely change so please use the
// low level functions if that's a problem.

// Package discordgo provides Discord binding for Go
package discordgo

import (
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// VERSION of DiscordGo, follows Semantic Versioning. (http://semver.org/)
const VERSION = "0.30.0"

// New creates a bot Discord session with the provided token.
// The token must be prefixed with "Bot " or "Bearer ", as before.
func New(token string) (s *Session, err error) {
	return newSession(token, AccountBot, nil)
}

// NewUser creates a raw user-account session. identity must describe the
// exact client that minted the token; it cannot be inferred from the token.
func NewUser(token string, identity IdentityProvider) (s *Session, err error) {
	if token == "" {
		return nil, ErrUserTokenRequired
	}
	if strings.HasPrefix(token, "Bot ") || strings.HasPrefix(token, "Bearer ") {
		return nil, ErrUserTokenPrefixed
	}
	if isNilIdentity(identity) {
		return nil, ErrIdentityRequired
	}
	s, err = newSession(token, AccountUser, identity)
	if err != nil {
		return nil, err
	}
	// User accounts are not gated by bot developer-portal privileged intents.
	s.Identify.Intents = IntentsAll
	return s, nil
}

func newSession(token string, account AccountType, identity IdentityProvider) (s *Session, err error) {

	// Create an empty Session interface.
	s = &Session{
		State:                              NewState(),
		Ratelimiter:                        NewRatelimiter(),
		StateEnabled:                       true,
		Compress:                           true,
		ShouldReconnectOnError:             true,
		ShouldReconnectVoiceOnSessionError: true,
		ShouldRetryOnRateLimit:             true,
		ShardID:                            0,
		ShardCount:                         1,
		MaxRestRetries:                     3,
		Client:                             &http.Client{Timeout: (20 * time.Second)},
		Dialer:                             websocket.DefaultDialer,
		Account:                            account,
		Identity:                           identity,
		UserAgent:                          "DiscordBot (https://github.com/bwmarrin/discordgo, v" + VERSION + ")",
		sequence:                           new(int64),
		LastHeartbeatAck:                   time.Now().UTC(),
	}

	s.Identify.Compress = true
	s.Identify.LargeThreshold = 250

	if account == AccountBot {
		s.Identify.Properties.OS = runtime.GOOS
		s.Identify.Properties.Browser = "DiscordGo v" + VERSION
		s.Identify.Intents = IntentsAllWithoutPrivileged
	} else {
		snapshot := sanitizeIdentitySnapshot(identity.Snapshot())
		s.UserAgent = snapshot.UserAgent
		s.setIdentitySnapshot(snapshot)
		s.qosInitializedAt = time.Now().UnixNano() / int64(time.Millisecond)
		s.lastTimeSpentSent = s.qosInitializedAt
		// Per-session HTTP/WebSocket transports must stay identity-bound.
		// The caller must supply a proxy/cookie-jar-bearing Client/Dialer;
		// later per-request WithClient/WithHeader overrides are rejected.
		if err = applyIdentityTransport(s, snapshot); err != nil {
			return nil, err
		}
	}

	s.setToken(token)

	return
}
