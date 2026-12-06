package cli

import "testing"

// compactLimit drives every agent's auto-compact trigger. It is derived from the INPUT budget
// (window minus the reply reservation), must stay proportional to it, and must stay below the
// gateway guard so the agent compacts before the gateway refuses a turn.
func TestCompactLimit(t *testing.T) {
	cases := []struct{ window, output, want int }{
		{0, 0, 0},
		{128000, 0, 102400},
		{300000, 0, 240000},
		// 1M window with a 64K reply reservation: budget 960K, trigger at 80% of that.
		{1000000, 65536, 747571},
		// A reply cap larger than the window is nonsense; fall back to the raw window.
		{128000, 200000, 102400},
	}
	for _, c := range cases {
		if got := compactLimit(c.window, c.output); got != c.want {
			t.Fatalf("compactLimit(%d,%d): want %d, got %d", c.window, c.output, c.want, got)
		}
	}
}

// compactPercent expresses the same rule for agents configured by ratio; it must never claim the
// whole window is available to the prompt.
func TestCompactPercent(t *testing.T) {
	cases := []struct{ window, output, want int }{
		{0, 0, 0},
		{128000, 0, 80},
		{1000000, 65536, 74},
		{100000, 90000, 8},
	}
	for _, c := range cases {
		if got := compactPercent(c.window, c.output); got != c.want {
			t.Fatalf("compactPercent(%d,%d): want %d, got %d", c.window, c.output, c.want, got)
		}
	}
}
