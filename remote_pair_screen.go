package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The pairing screen: the phone shows a code, this screen shows a code, and when they match the
// person presses Enter. Nothing is typed.
//
// Decision, 2026-12-06 (product owner): pairing is compare-and-press-Enter. Until then Enter only
// said the codes matched and the popup then asked for its own random code (gateCode) typed back, as
// every other gate still does. That typed code existed because a popup's contents cannot be read
// with capture-pane, so keys injected blind (tmux send-keys) could not know it. The owner chose one
// screen and one key for pairing, knowing what that removes: NOTHING here stops injected keys from
// pairing a phone whose request is on screen. Do not assume that protection exists for pairing, and
// do not restore the typed code for pairing without a new decision. Every other gate keeps its code.
//
// What is kept, at no cost to the person: Enter is ignored for pairEnterDelay after the screen is
// drawn for a request, so a key already in flight or typed ahead does not pair. Injected keys that
// wait longer still pair; the screen does not present the delay as a protection, or mention it.

const pairEnterDelay = 800 * time.Millisecond

func (m gateModel) pairNow() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

// showPair puts a new pairing attempt on screen and restarts the delay.
func (m gateModel) showPair(item *remoteGateItem) gateModel {
	m.pairShown, m.pairSince = item, m.pairNow()
	return m
}

// updatePair is the pairing screen's keys: Enter pairs, esc refuses, nothing else does anything.
// Enter approves the attempt this screen was drawn for, not its digits: the digits are four digits
// of the phone's key, so two different attempts can show the same ones.
func (m gateModel) updatePair(k tea.KeyPressMsg, r *loopRun) (tea.Model, tea.Cmd) {
	item := r.Remote
	switch k.String() {
	case "enter":
		if item != m.pairShown || m.pairNow().Sub(m.pairSince) < pairEnterDelay {
			return m, nil
		}
		gateConfirmMethod = "compared"
		m = m.decide(r, "paired", item.Decide)
		if m.mode == gateDone {
			m.pairShown = nil // single use: the attempt is spent
			n := m.doneN
			return m, tea.Tick(gateDoneFor, func(time.Time) tea.Msg { return gateDoneClose{n} })
		}
	case "esc":
		item.Refuse()
		m.remotePending, m.pairShown = nil, nil
		m = m.reload()
		m.result = "Pairing refused; nothing saved"
		return m, tea.Quit
	}
	return m, nil
}

// pairScreen is the one pairing screen: whose phone, the question, the code large, and under them
// the Enter button with esc beside it (below it when the popup is too narrow for both).
func (m gateModel) pairScreen(st gateStyle, item *remoteGateItem) (string, string) {
	p := item.Phone
	body := st.text(termSafe(p.Name)) + "\n" + st.muted(termSafe("fingerprint "+p.Fingerprint)) + "\n\n" +
		st.text("Does your phone show this code?") + "\n\n" +
		st.fg(st.th.Success).Bold(true).Render(bigDigits(phonePairCode(p.Static)))
	if m.result != "" {
		body += "\n\n" + st.text(termSafe(m.result))
	}
	// The button is the only control drawn as a box, and its border is thick: it reads as the
	// default without colour.
	button := lipgloss.NewStyle().Border(lipgloss.ThickBorder()).BorderForeground(lipgloss.Color(st.th.Focus)).
		Foreground(lipgloss.Color(st.th.Text)).Bold(true).Padding(0, 1).Render("Enter: they match, pair this phone")
	esc := st.muted("Esc: they do not match")
	if lipgloss.Width(button)+2+lipgloss.Width(esc) > max(m.w, 40)-4 {
		return body, lipgloss.JoinVertical(lipgloss.Center, button, esc)
	}
	return body, lipgloss.JoinHorizontal(lipgloss.Center, button, strings.Repeat(" ", 2), esc)
}
