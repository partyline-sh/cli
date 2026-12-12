package main

import (
	"fmt"
	"slices"
	"strings"
)

// Before the boundary screens restart or close a pane, it is checked to be running the session
// the confirmation was made for: the same pane, conversation id and recorded command. A pane that
// was closed, or that now runs something else, is skipped and named in the result.

// menuPaneNow is what a pane records now: its key (@ptln_key) and its encoded spec. ok false: the
// pane is gone. A variable so a test can stand in for tmux.
var menuPaneNow = func(pane string) (key, spec string, ok bool) {
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{@ptln_key}\t#{@ptln_spec}").Output()
	if err != nil {
		return "", "", false
	}
	key, spec, _ = strings.Cut(strings.TrimRight(string(out), "\n"), "\t")
	return key, spec, true
}

// menuSameSession says why the pane is no longer its row's session, or nil when it still is.
func menuSameSession(it tmuxMenuItem, what string) error {
	key, enc, ok := menuPaneNow(it.paneID)
	if !ok {
		return fmt.Errorf("not %s: tab %s is no longer open", what, it.num)
	}
	native := ""
	if nativeSessionID(key) {
		native = key
	}
	sp, _ := decodePaneSpec(enc)
	if native != it.nativeID || sp.Key != it.sessKey || !slices.Equal(sp.Argv, it.argv) {
		return fmt.Errorf("not %s: tab %s now runs another session than the one shown, so it was skipped", what, it.num)
	}
	return nil
}
