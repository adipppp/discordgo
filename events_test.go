package discordgo

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSessionsReplaceUnmarshalJSON(t *testing.T) {
	t.Run("array payload", func(t *testing.T) {
		raw := []byte(`[{"session_id":"abc","status":"online"}]`)
		var sr SessionsReplace
		if err := json.Unmarshal(raw, &sr); err != nil {
			t.Fatalf("unexpected error unmarshalling array: %v", err)
		}
		if !bytes.Equal(sr.Sessions, raw) {
			t.Errorf("got %s, want %s", sr.Sessions, raw)
		}
		// Ensure the stored slice is a copy of the input buffer.
		raw[0] = 'X'
		if sr.Sessions[0] != '[' {
			t.Errorf("Sessions slice aliased caller input buffer: %s", sr.Sessions)
		}
	})

	t.Run("whitespace-padded array payload", func(t *testing.T) {
		raw := []byte("  \n\t[{\"session_id\":\"xyz\"}]  ")
		want := []byte(`[{"session_id":"xyz"}]`)
		var sr SessionsReplace
		if err := json.Unmarshal(raw, &sr); err != nil {
			t.Fatalf("unexpected error unmarshalling padded array: %v", err)
		}
		if !bytes.Equal(sr.Sessions, want) {
			t.Errorf("got %s, want %s", sr.Sessions, want)
		}
	})

	t.Run("object payload", func(t *testing.T) {
		raw := []byte(`{"sessions":[{"session_id":"obj"}]}`)
		want := []byte(`[{"session_id":"obj"}]`)
		var sr SessionsReplace
		if err := json.Unmarshal(raw, &sr); err != nil {
			t.Fatalf("unexpected error unmarshalling object: %v", err)
		}
		if !bytes.Equal(sr.Sessions, want) {
			t.Errorf("got %s, want %s", sr.Sessions, want)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		var sr SessionsReplace
		if err := json.Unmarshal([]byte(`[{bad json`), &sr); err == nil {
			t.Fatal("expected error for invalid JSON, got nil")
		}
	})

	t.Run("unexpected json type", func(t *testing.T) {
		var sr SessionsReplace
		if err := json.Unmarshal([]byte(`"not-an-array"`), &sr); err == nil {
			t.Fatal("expected error for string JSON, got nil")
		}
	})
}
