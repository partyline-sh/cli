package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestRemoteAlertsCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := remoteAlerts(args, &out)
		return out.String(), err
	}
	state := func(out string) string {
		var got []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if f := strings.Fields(line); len(f) > 2 {
				got = append(got, f[0]+"="+f[1])
			}
		}
		return strings.Join(got, " ")
	}
	out, err := run()
	if err != nil || state(out) != "question=on loop=on mention=on turn=off job=on" {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(settingsPath()); !os.IsNotExist(err) {
		t.Fatal("listing wrote settings", err)
	}
	// Settings another check would refuse, and a key this version does not know: the write is not
	// blocked and both stay exactly as written.
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath(), []byte(`{"disputes":"nobody","builder":["no-such-engine"],"later_key":{"note":"a <b> & c","n":1.50},"remote_excluded":["chat"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if (loopSettings{Disputes: "nobody"}).validate() == nil {
		t.Fatal("the fixture must hold a setting validate refuses")
	}
	out, err = run("on", "turn")
	if err != nil || state(out) != "question=on loop=on mention=on turn=on job=on" {
		t.Fatal(out, err)
	}
	out, err = run("off", "question", "loop")
	if err != nil || state(out) != "question=off loop=off mention=on turn=on job=on" {
		t.Fatal(out, err)
	}
	if out, err = run(); err != nil || state(out) != "question=off loop=off mention=on turn=on job=on" {
		t.Fatal(out, err)
	}
	b, err := os.ReadFile(settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err = json.Unmarshal(b, &keys); err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	_ = json.Compact(&compact, b)
	for _, kept := range []string{`"disputes":"nobody"`, `"builder":["no-such-engine"]`, `"later_key":{"note":"a <b> & c","n":1.50}`, `"remote_excluded":["chat"]`, `"remote_push_alerts":["mention","turn","job"]`} {
		if !strings.Contains(compact.String(), kept) {
			t.Errorf("%s missing from %s", kept, compact.String())
		}
	}
	if len(keys) != 5 {
		t.Fatal(keys)
	}
	if info, err := os.Stat(settingsPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}
	// A settings screen saving later keeps the choice.
	if err = os.WriteFile(settingsPath(), []byte(`{"remote_push_alerts":["turn"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = saveSettings(loopSettings{AskMe: true}); err != nil {
		t.Fatal(err)
	}
	if out, _ = run(); state(out) != "question=off loop=off mention=off turn=on job=off" {
		t.Fatal("a settings save lost the alert kinds", out)
	}
	for _, args := range [][]string{{"on"}, {"off"}, {"list"}, {"turn"}, {"enable", "turn"}} {
		if _, err := run(args...); err == nil || !strings.Contains(err.Error(), "usage: ptln remote alerts") {
			t.Fatal(args, err)
		}
	}
	if err = os.WriteFile(settingsPath(), []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = run("on", "turn"); err == nil {
		t.Fatal("wrote over settings that could not be read")
	}
	if b, _ = os.ReadFile(settingsPath()); string(b) != "not json" {
		t.Fatal("unreadable settings replaced")
	}
}
