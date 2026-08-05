package daemon

import "testing"

func TestShouldResume(t *testing.T) {
	cases := []struct {
		name      string
		prev, now int
		want      bool
	}{
		// The reported bug: wearing a single bud, removing it and putting it
		// back. The old rule demanded a count of two whenever "pause when one
		// bud is removed" was on, so this could pause but never resume.
		{"single bud back in", 0, 1, true},

		// The accessory drops the connection when the last bud comes out, which
		// clears the live count to -1. Reconnecting with a bud in must still
		// read as an insertion or playback stays paused forever.
		{"reconnect with one bud in", -1, 1, true},
		{"reconnect with both in", -1, 2, true},

		{"second bud back in", 1, 2, true},
		{"both back in at once", 0, 2, true},

		// Removals are handled by the pause path, not here.
		{"one bud removed", 2, 1, false},
		{"both removed", 2, 0, false},
		{"still none in", 0, 0, false},
		{"unchanged", 1, 1, false},

		// Reconnecting with nothing worn must not start playback.
		{"reconnect with none in", -1, 0, false},
	}
	for _, c := range cases {
		if got := shouldResume(c.prev, c.now); got != c.want {
			t.Errorf("%s: shouldResume(%d, %d) = %v, want %v",
				c.name, c.prev, c.now, got, c.want)
		}
	}
}
