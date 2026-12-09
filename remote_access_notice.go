package main

import (
	"os"
	"path/filepath"
)

// After the upgrade that made phone access per session, a paired phone sees nothing until a
// session is turned on. The computer says so: once in the notice window, and in
// `ptln remote access ls` for as long as it is true. Nothing is turned on automatically, and
// nothing is sent to the phone about it.
const remoteAccessUpgradeText = "Phone access is now chosen for each session and is off until you turn it on, so your phone sees no session yet. In the ctrl-\\ menu press ⇧P on a session, or run: ptln remote access on <session> (ptln remote access lists them)."

// remoteAccessNothingChosen: a phone is paired and nothing at all is turned on.
func remoteAccessNothingChosen() bool {
	phones, err := remotePhones()
	if err != nil || len(phones) == 0 {
		return false
	}
	s, err := loadSettings()
	return err == nil && len(s.RemoteIncluded) == 0
}

func remoteAccessUpgradeNotice() {
	shown := filepath.Join(relayDir(), "access-notice-shown")
	if _, err := os.Stat(shown); err == nil || !remoteAccessNothingChosen() {
		return
	}
	if os.WriteFile(shown, nil, 0o600) == nil { // recorded first: a notice that cannot be recorded would repeat
		postNotice(remoteAccessUpgradeText)
	}
}
