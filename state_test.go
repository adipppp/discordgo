package discordgo

import "testing"

func TestState_GuildAddPreservesAndUpdatesName(t *testing.T) {
	t.Run("preserves existing name when update omits name", func(t *testing.T) {
		s := NewState()
		if err := s.GuildAdd(&Guild{ID: "g1", Name: "Original Guild"}); err != nil {
			t.Fatalf("initial GuildAdd returned error: %v", err)
		}

		if err := s.GuildAdd(&Guild{ID: "g1", Name: ""}); err != nil {
			t.Fatalf("update GuildAdd returned error: %v", err)
		}

		got, err := s.Guild("g1")
		if err != nil {
			t.Fatalf("State.Guild returned error: %v", err)
		}
		if got.Name != "Original Guild" {
			t.Errorf("Guild.Name = %q, want %q", got.Name, "Original Guild")
		}
	})

	t.Run("updates name when update provides non-empty name", func(t *testing.T) {
		s := NewState()
		if err := s.GuildAdd(&Guild{ID: "g1", Name: "Original Guild"}); err != nil {
			t.Fatalf("initial GuildAdd returned error: %v", err)
		}

		if err := s.GuildAdd(&Guild{ID: "g1", Name: "Renamed Guild"}); err != nil {
			t.Fatalf("update GuildAdd returned error: %v", err)
		}

		got, err := s.Guild("g1")
		if err != nil {
			t.Fatalf("State.Guild returned error: %v", err)
		}
		if got.Name != "Renamed Guild" {
			t.Errorf("Guild.Name = %q, want %q", got.Name, "Renamed Guild")
		}
	})
}
