package main

import (
	"path/filepath"
	"strings"
)

// renameMenuSession is r in the ctrl-\ menu's Sessions tab: the same saved name the launcher's r
// writes (the session's sidecar entry, which every later label reads), put on the live pane and its
// window at once. An empty name clears it back to the tool · project default.
//
// The name is saved under the tab's key and under its engine's conversation id, where that is
// known (session_names.go): a Codex still under its launch placeholder is paired with its thread
// here, so the name survives the placeholder.
func renameMenuSession(it tmuxMenuItem, name string) error {
	sp, ok := paneSpec(it.paneID)
	keys := []string{it.sessKey, it.nativeID}
	if ok {
		keys = append(keys, sp.Key)
		if id := codexPaneThread(sp, tmuxHeldKeys()); id != "" {
			keys = append(keys, id)
		}
	}
	setSessionName(name, keys...)
	if !ok {
		// An untagged pane (a shell): only its window carries a name.
		if name == "" {
			return tmuxCmd("set-option", "-w", "-t", it.paneID, "automatic-rename", "on").Run()
		}
		return tmuxCmd("rename-window", "-t", it.paneID, name).Run()
	}
	if name == "" {
		name = sp.Engine + " · " + filepath.Base(sp.Dir)
		if sp.Engine == "" || sp.Dir == "" {
			name = strings.TrimSpace(it.engine + " · " + filepath.Base(sp.Dir))
		}
	}
	sp.Label = name
	tagTmuxPane(it.paneID, sp)
	if out, err := tmuxCmd("display-message", "-p", "-t", it.paneID, "#{window_id}").Output(); err == nil {
		tmuxRenameForPanes(strings.TrimSpace(string(out)))
	}
	return nil
}
