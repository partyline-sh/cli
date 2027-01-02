package main

import (
	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/brand"
)

// ⇧P on Jobs turns the "jobs" phone switch on or off (screen_phone.go), and the Jobs · Schedule ·
// Runs strip shows ☎ while it is on. Not while a form, a confirmation or a feedback note has the
// keys: there P is text or nothing. As every read and change of Jobs, it runs in a command.

// jobsPhoneHint is the key's entry on the Jobs key lines.
var jobsPhoneHint = brand.ShiftKey(menuPhoneKey) + " phone"

// jobsPhoneDone is a press's result: the switch's state and what the command said.
type jobsPhoneDone struct {
	on   bool
	note string
}

// jobsPhoneToggle is a variable so a test can count presses without a settings file.
var jobsPhoneToggle = func(drawn bool) (bool, string) { return screenPhoneToggle("jobs", drawn) }

// phoneKey takes ⇧P; ok is false for any other key.
func (m jobsTabModel) phoneKey(key tea.KeyPressMsg) (jobsTabModel, tea.Cmd, bool) {
	if key.Text != menuPhoneKey {
		return m, nil, false
	}
	drawn := m.phone
	return m, func() tea.Msg {
		on, note := jobsPhoneToggle(drawn)
		return jobsPhoneDone{on: on, note: note}
	}, true
}

// phoneMark is the strip's ☎ while the switch is on, with the gap before it.
func (m jobsTabModel) phoneMark() string {
	if mark := screenPhoneMark(m.phone, m.ascii); mark != "" {
		return "  " + m.ink(mark, m.theme.Focus)
	}
	return ""
}
