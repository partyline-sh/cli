package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Which events send a push alert, kept as remote_push_alerts in settings.json. A message reaches
// the mailbox whatever is chosen here; only the alert changes.
const (
	alertQuestion = "question" // an agent calls a tool that asks the person something and waits
	alertLoop     = "loop"     // a loop needs the person, or has failed or finished
	alertMention  = "mention"  // a chat message addressed to or mentioning the person
	alertTurn     = "turn"     // an agent finished a turn
	alertJob      = "job"      // a job is blocked by an ended run whose processes may remain
)

// pushAlertList is every kind, in the order they are listed and saved.
var pushAlertList = []struct{ Kind, What string }{
	{alertQuestion, "an agent asks you a question and waits for the answer"},
	{alertLoop, "a loop fails, waits for you, or finishes"},
	{alertMention, "a chat message is addressed to you or mentions you"},
	{alertTurn, "an agent finishes a turn"},
	{alertJob, "a job is blocked by a stopped run whose processes may remain"},
}

// With nothing saved, a finished turn does not alert: that is an alert for every reply.
var pushAlertDefault = []string{alertQuestion, alertLoop, alertMention, alertJob}

// pushAlertKinds is the kinds that are on. No setting, or one that is not a list of strings, is
// the default; an empty list is no alerts; a kind this version does not know is ignored.
func pushAlertKinds(raw json.RawMessage) map[string]bool {
	var list []string
	if json.Unmarshal(raw, &list) != nil || list == nil {
		list = pushAlertDefault
	}
	on := map[string]bool{}
	for _, kind := range list {
		for _, known := range pushAlertList {
			if kind == known.Kind {
				on[kind] = true
			}
		}
	}
	return on
}

// pushAlertOn reads the settings each time, so a change applies to the next message without a
// restart. Callers ask only once a row would alert, never per transcript line. Settings that
// cannot be read alert for nothing: the person may have turned the kind off.
func pushAlertOn(kind string) bool {
	s, err := loadSettings()
	return err == nil && pushAlertKinds(s.RemotePushAlerts)[kind]
}

// updatePushAlerts rewrites only remote_push_alerts. It edits the file's keys as raw JSON, not
// through loopSettings: a key this version does not know, or a value another check would refuse,
// stays as written and does not block the change. Keys are written in alphabetical order.
func updatePushAlerts(update func(on map[string]bool)) (map[string]bool, error) {
	var on map[string]bool
	err := withSettingsLock(func() error {
		keys := map[string]json.RawMessage{}
		b, err := os.ReadFile(settingsPath())
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && json.Unmarshal(b, &keys) != nil {
			return fmt.Errorf("%s is not a JSON object; fix it first", settingsPath())
		}
		on = pushAlertKinds(keys["remote_push_alerts"])
		update(on)
		list := []string{}
		for _, known := range pushAlertList {
			if on[known.Kind] {
				list = append(list, known.Kind)
			}
		}
		keys["remote_push_alerts"], _ = json.Marshal(list)
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false) // values are kept as written, not re-escaped
		enc.SetIndent("", "  ")
		if err := enc.Encode(keys); err != nil {
			return err
		}
		if err := os.Chmod(stateDir(), 0o700); err != nil {
			return err
		}
		return relayPrivateFile(settingsPath(), out.Bytes())
	})
	return on, err
}

func pushAlertKnown(kind string) bool {
	for _, known := range pushAlertList {
		if kind == known.Kind {
			return true
		}
	}
	return false
}

func pushAlertNames() string {
	var names []string
	for _, known := range pushAlertList {
		names = append(names, known.Kind)
	}
	return strings.Join(names, ", ")
}
