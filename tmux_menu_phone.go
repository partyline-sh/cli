package main

import (
	"bytes"
	"strings"
)

// Phone access from the ctrl-\ menu. ⇧P on a session row turns that session on or off for the
// phone through the same code as `ptln remote access on|off`, and a row that is on shows ☎.
// p alone was taken: it opens phone setup.
const menuPhoneKey = "P"

// menuPhoneGlyph fills the one cell between a row's marker and its number, which is otherwise
// blank: nothing in the row moves when it appears, and it is a shape, not a colour.
func menuPhoneGlyph(it tmuxMenuItem, motion surfaceMotion) string {
	switch {
	case !it.phone:
		return " "
	case motion.prefs.ASCII:
		return "p"
	}
	return "☎"
}

// menuPhoneRow is what a session row IS for phone access, and the one place that decides it:
// the mark and the toggle both read it, so they cannot disagree.
//
// on is every grant of this row that is turned on: its conversation's id and, when the pane is
// a shell, the shell's own id. Either one lets something of the row reach the phone (the
// conversation its transcript, input and mailbox; the shell its screen), so a row with any of
// them on shows ☎ and a press turns all of them off. want is the id a press turns on when
// none is: the conversation where there is one, else the shell (by its pane until it has an id).
type menuPhoneRow struct {
	on   []string
	want string
}

func menuPhoneRowOf(row map[string]string, included map[string]bool) menuPhoneRow {
	var r menuPhoneRow
	conversation := remoteRowID(row)
	shell := ""
	if declaredShell(row["engine"]) || row["detected"] == "true" {
		shell = remoteConversationID("", row["key"])
		if row["detected"] != "true" {
			conversation = ""
		}
	}
	for _, id := range []string{conversation, shell} {
		if id != "" && included[id] {
			r.on = append(r.on, id)
		}
	}
	switch {
	case conversation != "":
		r.want = conversation
	case row["detected"] == "true":
		// an engine Partyline cannot identify: nothing to turn on for it
	case shell != "":
		r.want = shell
	case row["key"] == "" && declaredShell(row["engine"]):
		r.want = "terminal:" + row["pane"]
	}
	return r
}

func menuPhoneIncluded() (map[string]bool, error) {
	s, err := loadSettings()
	included := map[string]bool{}
	for _, id := range s.RemoteIncluded {
		included[id] = true
	}
	return included, err
}

// menuPhoneAccess toggles a session row and returns its new state and the line for the hint row:
// what the command printed, or why it refused. The direction comes from the state as it is now.
// When that is not what the row showed when it was drawn, nothing is done: the row is redrawn
// and the person presses again, so a press never turns on what the row showed as on.
func menuPhoneAccess(it tmuxMenuItem) (on bool, note string) {
	included, err := menuPhoneIncluded()
	if err != nil {
		return it.phone, "phone access refused: settings unavailable; inspect with ptln remote access"
	}
	var row menuPhoneRow
	found := false
	for _, r := range remotePaneInventory(it.paneID) {
		if r["pane"] == it.paneID {
			row, found = menuPhoneRowOf(r, included), true
		}
	}
	if !found {
		return false, "phone access refused: this session is no longer open; inspect with ptln remote access"
	}
	if now := len(row.on) > 0; now != it.phone {
		return now, "phone access changed since this was drawn; press again"
	}
	var out bytes.Buffer
	if len(row.on) > 0 {
		for _, id := range row.on {
			if err := remoteAccess([]string{"off", id}, &out); err != nil {
				return true, err.Error()
			}
		}
	} else {
		if row.want == "" {
			return false, "phone access refused: this session has no stable id yet; inspect with ptln remote access"
		}
		if err := remoteAccess([]string{"on", row.want}, &out); err != nil {
			return false, err.Error()
		}
	}
	note = strings.Join(strings.Fields(out.String()), " ")
	if phones, err := remotePhones(); err == nil && len(phones) == 0 {
		note += " No phone is paired yet: ptln remote pair."
	}
	return len(row.on) == 0, note
}

func (m menuModel) togglePhone() menuModel {
	m.armed = -1
	if m.sel < 0 || m.sel >= len(m.items) || m.items[m.sel].paneID == "" {
		m.note = "phone access refused: this row is not a session; inspect with ptln remote access"
		return m
	}
	m.items[m.sel].phone, m.note = m.act.phone(m.items[m.sel])
	return m
}

// menuPhoneMarks sets the ☎ on the rows that are on. With nothing turned on it asks tmux nothing.
func menuPhoneMarks(items []tmuxMenuItem) {
	included, err := menuPhoneIncluded()
	sessions := false
	for id := range included {
		sessions = sessions || remoteAccessID.MatchString(id)
	}
	if err != nil || !sessions {
		return
	}
	rows := map[string]map[string]string{}
	for _, row := range remoteSessionInventory() {
		rows[row["pane"]] = row
	}
	for i, it := range items {
		if row := rows[it.paneID]; row != nil {
			items[i].phone = len(menuPhoneRowOf(row, included).on) > 0
		}
	}
}
