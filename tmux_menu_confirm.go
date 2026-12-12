package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// How the ctrl-\ menu confirms what cannot be undone (closing a session or every session, moving a
// folder into a boundary, restarting sessions, taking a folder out, removing a boundary). The key
// that asks for it only arms it and puts a prompt on screen; the action needs a different key, y
// (l too, on a move: do it and restart the others later), and that key counts only when
//   - it is not a key held down (the terminal's repeat flag),
//   - it arrives at least confirmWait after the arming key, so the prompt has been on screen, and
//   - it is not part of a burst (keys under burstGap apart are typed by no hand: a paste the
//     terminal did not bracket, or a held key the terminal does not flag).
// A bracketed paste disarms everything. A y that is too soon is ignored and leaves the prompt up.

const (
	menuConfirmKey = "y"
	confirmWait    = 300 * time.Millisecond
	burstGap       = 30 * time.Millisecond
)

// menuNow is the menu's clock, read once per key press. A variable so a test can space keys out
// or send them as a burst.
var menuNow = time.Now

// keyGate is when the key being handled arrived, the one before it, and when a confirm was armed.
type keyGate struct {
	at, prev, armedAt time.Time
	repeat            bool
}

// noteKey records a key press as it arrives.
func (g *keyGate) noteKey(k tea.KeyPressMsg) {
	g.prev, g.at, g.repeat = g.at, menuNow(), k.IsRepeat
}

// arm starts the wait for a confirmation at the key being handled.
func (g *keyGate) arm() { g.armedAt = g.at }

// confirms says whether k confirms what is armed: the confirm key (or another the screen names),
// typed by a hand, after the prompt has been up.
func (g keyGate) confirms(k tea.KeyPressMsg, keys ...string) bool {
	if len(keys) == 0 {
		keys = []string{menuConfirmKey}
	}
	ok := false
	for _, want := range keys {
		ok = ok || k.Text == want
	}
	return ok && g.deliberate()
}

// deliberate: the key being handled is not held, not in a burst, and not too soon after arming.
func (g keyGate) deliberate() bool {
	if g.repeat || g.at.Sub(g.armedAt) < confirmWait {
		return false
	}
	return g.prev.IsZero() || g.at.Sub(g.prev) >= burstGap
}

// tooSoon is what the hint line says when a confirm key came too soon or in a burst.
const tooSoon = "not done: that came too soon after the prompt, or with other keys at once. Press y again"
