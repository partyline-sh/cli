package main

import "partyline.sh/partyline/internal/brand"

// ⇧P on the Loops board turns the "loops" phone switch on or off (screen_phone.go), and the
// heading shows ☎ while it is on. Only on the board itself: the search line and a backlog entry
// take P as text, and an open card, the editor and the Contractors tab do not offer it.

// tabPhoneActions is what ⇧P does; nil in tabActions leaves the key with no effect and no mark.
type tabPhoneActions struct {
	on     func() bool
	toggle func(drawn bool) (on bool, note string)
}

func tabPhoneStore() *tabPhoneActions {
	return &tabPhoneActions{
		on:     func() bool { return screenPhoneOn("loops") },
		toggle: func(drawn bool) (bool, string) { return screenPhoneToggle("loops", drawn) },
	}
}

// tabPhoneHint is the key's entry on the board's key line.
var tabPhoneHint = brand.ShiftKey(menuPhoneKey) + " phone"

// loadPhone reads the switch with the board, in load.
func (m *tabModel) loadPhone() {
	if m.act.phone != nil {
		m.phone = m.act.phone.on()
	}
}

// togglePhone is ⇧P: the switch turned the other way from what the heading shows, and what the
// command said, or why it refused, on the key line until the next key.
func (m tabModel) togglePhone() tabModel {
	if m.act.phone == nil {
		return m
	}
	m.phone, m.deleteNote = m.act.phone.toggle(m.phone)
	return m
}

// phoneMark is the heading's ☎ while the switch is on, with the gap before it.
func (m tabModel) phoneMark(st gateStyle) string {
	if mark := screenPhoneMark(m.phone, m.motion.prefs.ASCII); mark != "" {
		return "  " + st.fg(st.th.Focus).Render(mark)
	}
	return ""
}
