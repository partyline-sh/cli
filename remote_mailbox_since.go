package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

// Turning phone access on starts mailbox collection from that moment. The collector skips a
// source while its conversation is off and keeps the place it had reached, and a conversation
// never collected would start thirty days back; either way, without this, what was written
// while access was off would be queued the moment it was turned on. The time each conversation
// was last turned on is kept here, and the collector takes nothing older (remoteMailboxSince).
// The live transcript is not affected: it still shows history.
//
// It is a file of its own, not the outbox: turning access on must not create a mailbox store
// on a computer where no phone has asked for delivery.
func remoteAccessSincePath() string { return filepath.Join(stateDir(), "phone-access-since.json") }

func loadRemoteAccessSince() map[string]time.Time {
	since := map[string]time.Time{}
	if b, err := os.ReadFile(remoteAccessSincePath()); err == nil {
		_ = json.Unmarshal(b, &since)
	}
	return since
}

// remoteAccessTurnedOn records the moment, before the list is written, so no collector can see
// the conversation included without it. Called with no settings lock held.
func remoteAccessTurnedOn(id string, now time.Time) error {
	return withSettingsLock(func() error {
		since := loadRemoteAccessSince()
		since[id] = now.UTC()
		b, _ := json.Marshal(since)
		return relayPrivateFile(remoteAccessSincePath(), append(b, '\n'))
	})
}

// remoteMailboxSince moves a source's starting point up to when its conversation was turned on.
// It writes once per turning-on, in the collector, where the store already exists.
func remoteMailboxSince(o *mailbox.Outbox, s mailboxSource, since map[string]time.Time) error {
	turnedOn := since[s.ID]
	if turnedOn.IsZero() {
		return nil
	}
	raw, err := o.CollectState(s.Path)
	if err != nil {
		return err
	}
	var p mailboxCollectPosition
	if len(raw) != 0 {
		if err = json.Unmarshal(raw, &p); err != nil {
			return err
		}
	}
	if !p.Since.Before(turnedOn) {
		return nil
	}
	p.Since = turnedOn
	b, _ := json.Marshal(p)
	return o.CollectSave(s.Path, b, s.ID, "")
}
