package cli

import "testing"

// compactLimit drives every agent's auto-compact trigger; it must stay proportional to the
// window and stay below the gateway guard so the agent compacts before the gateway refuses.
func TestCompactLimit(t *testing.T) {
	cases := map[int]int{0: 0, 128000: 102400, 300000: 240000}
	for window, want := range cases {
		if got := compactLimit(window); got != want {
			t.Fatalf("compactLimit(%d): want %d, got %d", window, want, got)
		}
	}
}
