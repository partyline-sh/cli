package tokenuse

import "testing"

func TestUsageCountsBothEnginesAlike(t *testing.T) {
	claude := Usage{In: 6, Out: 258, CacheRead: 21095, CacheCreate: 3101}
	if got := claude.Tokens(); got != (Tokens{In: 3107, Out: 258, Cached: 21095}) {
		t.Errorf("claude tokens = %+v", got)
	}
	if got := claude.Classes(claude.CacheCreate); got != (Classes{Input: 6, CacheWrite: 3101, CacheRead: 21095, Output: 258}) {
		t.Errorf("claude classes = %+v", got)
	}
	// Codex's cached input is part of its input.
	codex := Usage{In: 1000, Out: 50, Cached: 800}
	if got := codex.Tokens(); got != (Tokens{In: 200, Out: 50, Cached: 800}) {
		t.Errorf("codex tokens = %+v", got)
	}
	if got := codex.Classes(0); got != (Classes{Input: 200, CacheRead: 800, Output: 50}) {
		t.Errorf("codex classes = %+v", got)
	}
	if got := (Usage{In: 10, Cached: 30}).Classes(0); got.Input != 0 {
		t.Errorf("more cached than input must not go negative: %+v", got)
	}
}
