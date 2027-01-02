package main

import (
	"bytes"
	"slices"
	"strings"
)

// Phone access for what a screen shows: ⇧P on the Loops board turns the "loops" switch on or off,
// on Jobs the "jobs" switch, as ⇧P on a session row does for that session (tmux_menu_phone.go).
// Every press goes through `ptln remote access on|off` (remoteAccess), so its refusals, its events
// and the rule that a phone-enabled pane cannot change access all hold. The chat room has no such
// key: its message box always has the keys. The web page has the same switches
// (phone_web.go).

// screenPhoneOn says whether the switch is on now; a settings file that cannot be read is off.
func screenPhoneOn(id string) bool {
	s, err := loadSettings()
	return err == nil && slices.Contains(s.RemoteIncluded, id)
}

// screenPhoneToggle turns the switch the other way from drawn, what the screen showed when the
// key was pressed, and returns its state and the line to show. As on a session row, when drawn is
// not the state now nothing is done: the screen is redrawn and the person presses again, so a
// press never turns on what was shown as on.
func screenPhoneToggle(id string, drawn bool) (on bool, note string) {
	s, err := loadSettings()
	if err != nil {
		return drawn, "phone access refused: settings unavailable; inspect with ptln remote access"
	}
	if now := slices.Contains(s.RemoteIncluded, id); now != drawn {
		return now, "phone access changed since this was drawn; press again"
	}
	verb := "on"
	if drawn {
		verb = "off"
	}
	var out bytes.Buffer
	if err := remoteAccess([]string{verb, id}, &out); err != nil {
		return drawn, err.Error()
	}
	note = strings.Join(strings.Fields(out.String()), " ")
	if phones, err := remotePhones(); err == nil && len(phones) == 0 {
		note += " No phone is paired yet: ptln remote pair."
	}
	return !drawn, note
}

// screenPhoneMark is what a screen's heading shows while its switch is on: ☎, or p where the
// terminal draws plain text (menuPhoneGlyph's choice), and nothing while it is off.
func screenPhoneMark(on, ascii bool) string {
	switch {
	case !on:
		return ""
	case ascii:
		return "p"
	}
	return "☎"
}
