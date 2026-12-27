package main

import (
	"os"
	"path/filepath"
)

// loopSession is the session a loop belongs to: the one that started it, or, for a backlog item
// started from the Loops board or by the watcher, the one that put the item there.
type loopSession struct {
	Keys    []string `json:"keys,omitempty"`    // its identities: tmux pane, session key
	Engine  string   `json:"engine,omitempty"`  // claude, codex or gemini
	PID     int      `json:"pid,omitempty"`     // the engine's process, and when it started
	Started string   `json:"started,omitempty"` // (a pid is reused; the pair is not)
	Pane    string   `json:"pane,omitempty"`    // the pane found from its ancestry, for the hooks check
	// Checkout is the checkout the session was working in when it was recorded, and AccountHome
	// its engine's account directory there: what a backlog item bound to it goes by later, from a
	// process that is not the session (loop_backlog_start.go, loop_backlog_allowance.go).
	Checkout    string `json:"checkout,omitempty"`
	AccountHome string `json:"account_home,omitempty"`
}

// callingSession is the session this process runs in. Outside one it has no keys.
func callingSession() loopSession {
	who := sessionWithKeys(chatSelfKeys(""))
	who.Pane = chatAncestorPane()
	if cwd, err := os.Getwd(); err == nil {
		who.Checkout, _ = gitMem(cwd, "rev-parse", "--show-toplevel")
		if !filepath.IsAbs(who.Checkout) {
			who.Checkout = "" // not in a checkout: git's message is not a path
		}
	}
	if accountEnv(who.Engine) != "" {
		who.AccountHome = configHome(who.Engine)
	}
	return who
}

// sessionWithKeys is the session with these identities whose engine this process descends from.
func sessionWithKeys(keys []string) loopSession {
	pid, engine := engineAncestor()
	return loopSession{Keys: keys, Engine: engine, PID: pid, Started: processStarted(pid)}
}

// sessionAlive: the engine process recorded for the session still runs. A variable so tests need
// no engine.
var sessionAlive = func(s loopSession) bool {
	return len(s.Keys) > 0 && s.PID > 0 && s.Started != "" && processStarted(s.PID) == s.Started
}
