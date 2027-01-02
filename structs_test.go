// Discordgo - Discord bindings for Go
// Available at https://github.com/adipppp/discordgo

// Copyright 2015-2016 Bruce Marriner <bruce@sqls.net>.  All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package discordgo

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuild_UnmarshalJSON(t *testing.T) {
	t.Run("top-level name", func(t *testing.T) {
		raw := []byte(`{"id":"123","name":"Top Level Guild","permissions":"2147483647","features":["COMMUNITY"],"roles":[{"id":"r1","name":"Admin"}],"channels":[{"id":"c1","name":"general"}],"voice_states":[{"user_id":"u1","channel_id":"v1"}]}`)
		var g Guild
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if g.ID != "123" {
			t.Errorf("Guild.ID = %q, want %q", g.ID, "123")
		}
		if g.Name != "Top Level Guild" {
			t.Errorf("Guild.Name = %q, want %q", g.Name, "Top Level Guild")
		}
		if g.Permissions != 2147483647 {
			t.Errorf("Guild.Permissions = %d, want %d", g.Permissions, 2147483647)
		}
		if len(g.Features) != 1 || g.Features[0] != "COMMUNITY" {
			t.Errorf("Guild.Features = %v, want [COMMUNITY]", g.Features)
		}
		if len(g.Roles) != 1 || g.Roles[0].ID != "r1" {
			t.Errorf("Guild.Roles = %+v, want role r1", g.Roles)
		}
		if len(g.Channels) != 1 || g.Channels[0].ID != "c1" {
			t.Errorf("Guild.Channels = %+v, want channel c1", g.Channels)
		}
		if len(g.VoiceStates) != 1 || g.VoiceStates[0].UserID != "u1" {
			t.Errorf("Guild.VoiceStates = %+v, want voice state for u1", g.VoiceStates)
		}
	})

	t.Run("properties name fallback", func(t *testing.T) {
		raw := []byte(`{"id":"456","properties":{"name":"Nested Guild"},"permissions":"8","features":["VERIFIED"],"roles":[{"id":"r2","name":"Mod"}],"emojis":[{"id":"e1","name":"wave"}],"voice_states":[{"user_id":"u2","channel_id":"v2"}]}`)
		var g Guild
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if g.ID != "456" {
			t.Errorf("Guild.ID = %q, want %q", g.ID, "456")
		}
		if g.Name != "Nested Guild" {
			t.Errorf("Guild.Name = %q, want %q", g.Name, "Nested Guild")
		}
		if g.Permissions != 8 {
			t.Errorf("Guild.Permissions = %d, want %d", g.Permissions, 8)
		}
		if len(g.Features) != 1 || g.Features[0] != "VERIFIED" {
			t.Errorf("Guild.Features = %v, want [VERIFIED]", g.Features)
		}
		if len(g.Roles) != 1 || g.Roles[0].ID != "r2" {
			t.Errorf("Guild.Roles = %+v, want role r2", g.Roles)
		}
		if len(g.Emojis) != 1 || g.Emojis[0].ID != "e1" {
			t.Errorf("Guild.Emojis = %+v, want emoji e1", g.Emojis)
		}
		if len(g.VoiceStates) != 1 || g.VoiceStates[0].UserID != "u2" {
			t.Errorf("Guild.VoiceStates = %+v, want voice state for u2", g.VoiceStates)
		}
	})

	t.Run("top-level name takes precedence over properties name", func(t *testing.T) {
		raw := []byte(`{"id":"789","name":"Canonical Name","properties":{"name":"Nested Name"}}`)
		var g Guild
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if g.Name != "Canonical Name" {
			t.Errorf("Guild.Name = %q, want %q", g.Name, "Canonical Name")
		}
	})

	t.Run("empty top-level name falls back to properties name", func(t *testing.T) {
		raw := []byte(`{"id":"790","name":"","properties":{"name":"Fallback Name"}}`)
		var g Guild
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if g.Name != "Fallback Name" {
			t.Errorf("Guild.Name = %q, want %q", g.Name, "Fallback Name")
		}
	})

	t.Run("ready and guild events decode properties name", func(t *testing.T) {
		var r Ready
		if err := json.Unmarshal([]byte(`{"guilds":[{"id":"g1","properties":{"name":"Ready Guild"}}]}`), &r); err != nil {
			t.Fatalf("Ready unmarshal error: %v", err)
		}
		if len(r.Guilds) != 1 || r.Guilds[0].Name != "Ready Guild" {
			t.Errorf("Ready.Guilds = %+v, want guild named %q", r.Guilds, "Ready Guild")
		}

		var gc GuildCreate
		if err := json.Unmarshal([]byte(`{"id":"g2","properties":{"name":"Created Guild"}}`), &gc); err != nil {
			t.Fatalf("GuildCreate unmarshal error: %v", err)
		}
		if gc.Guild == nil || gc.Name != "Created Guild" {
			t.Errorf("GuildCreate.Name = %q, want %q", gc.Name, "Created Guild")
		}

		var gu GuildUpdate
		if err := json.Unmarshal([]byte(`{"id":"g3","properties":{"name":"Updated Guild"}}`), &gu); err != nil {
			t.Fatalf("GuildUpdate unmarshal error: %v", err)
		}
		if gu.Guild == nil || gu.Name != "Updated Guild" {
			t.Errorf("GuildUpdate.Name = %q, want %q", gu.Name, "Updated Guild")
		}

		var gd GuildDelete
		if err := json.Unmarshal([]byte(`{"id":"g4","properties":{"name":"Deleted Guild"}}`), &gd); err != nil {
			t.Fatalf("GuildDelete unmarshal error: %v", err)
		}
		if gd.Guild == nil || gd.Name != "Deleted Guild" {
			t.Errorf("GuildDelete.Name = %q, want %q", gd.Name, "Deleted Guild")
		}
	})

	t.Run("marshal json omits properties field", func(t *testing.T) {
		g := Guild{ID: "1", Name: "Acme", Permissions: 8}
		b, err := json.Marshal(&g)
		if err != nil {
			t.Fatalf("unexpected marshal error: %v", err)
		}
		if strings.Contains(string(b), `"properties"`) {
			t.Errorf("marshaled Guild unexpectedly contains properties: %s", b)
		}
	})
}

func TestMember_DisplayName(t *testing.T) {
	user := &User{
		GlobalName: "Global",
	}
	t.Run("no server nickname set", func(t *testing.T) {
		m := &Member{
			Nick: "",
			User: user,
		}
		want := user.DisplayName()
		if dn := m.DisplayName(); dn != want {
			t.Errorf("Member.DisplayName() = %v, want %v", dn, want)
		}
	})
	t.Run("server nickname set", func(t *testing.T) {
		m := &Member{
			Nick: "Server",
			User: user,
		}
		if dn := m.DisplayName(); dn != m.Nick {
			t.Errorf("Member.DisplayName() = %v, want %v", dn, m.Nick)
		}
	})
}
