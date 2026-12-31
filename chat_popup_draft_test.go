package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A paste and text back from the editor are kept as the draft at once, like a typed key.
func TestChatPopupSavesPastedAndEditedDrafts(t *testing.T) {
	m, _ := testChatPopup(t)
	var saved string
	m.saveTail = func(d string) { saved = d }
	nm, _ := m.Update(tea.PasteMsg{Content: "pasted"})
	if saved != "pasted" {
		t.Errorf("after a paste the draft is %q", saved)
	}
	nm, _ = nm.(chatPopup).Update(chatEdited{text: "edited\n"})
	if saved != "edited" {
		t.Errorf("after the editor the draft is %q", saved)
	}
}

// The chat room has no phone key: its message box always has the keys, so a capital P is typed
// and phone access stays as it was. The chat switch is on the web page and in the command.
func TestChatRoomTypesCapitalPAndHasNoPhoneKey(t *testing.T) {
	m, _ := testChatPopup(t)
	m = chatType(m, "P")
	if got := m.in.ed.String(); got != "P" {
		t.Fatalf("the input is %q", got)
	}
	if s, _ := loadSettings(); len(s.RemoteIncluded) != 0 {
		t.Fatal("a P in the chat room changed phone access", s.RemoteIncluded)
	}
}
