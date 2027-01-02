package main

import "time"

// Every menu test types its keys a second apart, as a hand does, unless it sets menuNow itself
// (keysAt): a confirmation is then done by its y, not held back as a burst.
func init() { menuNow = keysAt(time.Second) }

// keysAt is a clock that moves on by step at each key.
func keysAt(step time.Duration) func() time.Time {
	t := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return func() time.Time {
		t = t.Add(step)
		return t
	}
}
