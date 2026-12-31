package main

import (
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

// The phone tells "this switch is off" from any other refusal by the rule's words (mobile's
// phone-access notice). Each of the three topics it subscribes to is refused in those words
// while its switch is off, and nothing else is.
func TestRemoteSwitchOffRefusalNamesTheSwitch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for topic, id := range map[string]string{"board": "loops", "jobs": "jobs", "chat": "chat"} {
		err := remoteTopicAccess(topic)
		if err == nil || !strings.Contains(err.Error(), "phone access is off for "+id) {
			t.Errorf("%s: %v", topic, err)
		}
	}
	chooseRemoteAccess(t, "loops", "jobs", "chat")
	for _, topic := range []string{"board", "jobs", "chat"} {
		if err := remoteTopicAccess(topic); err != nil {
			t.Errorf("%s with its switch on: %v", topic, err)
		}
	}
}

// No phone request changes a switch: there is no command for it, and an unknown one is refused.
func TestRemoteNoRequestTurnsASwitch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, kind := range []string{"access_on", "remote_access", "phone_access", "switch"} {
		if err := remoteRequestAccess(remote.Message{Type: kind, Data: map[string]any{"id": "loops"}}); err == nil || !strings.Contains(err.Error(), "no phone access rule") {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if s, _ := loadSettings(); len(s.RemoteIncluded) != 0 {
		t.Fatal(s.RemoteIncluded)
	}
}
