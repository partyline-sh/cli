package main

import (
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

// A subscription that cannot be served is answered once, with the rule that refused it, and
// is not held open: nothing is retried and nothing more is sent for that pane.
func TestPhoneRefusalNamesItsRuleOnce(t *testing.T) {
	tmuxTestServer(t, "ptln-review-refusal-causes")
	_, phone := remoteInputFixture(t)
	split := func(pane string) string {
		out, err := tmuxCmd("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", pane, "sleep", "60").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	off := openTagged(t, Spec{Engine: "codex", Key: "off", Argv: []string{"sleep", "60"}})
	on := openTagged(t, Spec{Engine: "codex", Key: "on", Argv: []string{"sleep", "60"}})
	shell := openTagged(t, Spec{Key: "terminal:two-engines", Argv: []string{"bash"}})
	live := openTagged(t, Spec{Key: "terminal:live", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "codex:on", "terminal:two-engines", "terminal:live")
	contractorPane := func(id, parent string) string {
		args := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", contractorSession() + ":", "-n", id, "sleep", "60"}
		if !contractorSessionLive() {
			args = []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", contractorSession(), "-n", id, "sleep", "60"}
		}
		out, err := tmuxCmd(args...).Output()
		if err != nil {
			t.Fatal(err)
		}
		pane := strings.TrimSpace(string(out))
		if err := (&contractor{ID: id, State: "running", Parent: parent, Window: windowOf(t, pane), Pane: pane}).save(); err != nil {
			t.Fatal(err)
		}
		return pane
	}
	owned := contractorPane("abc001", "codex:off")
	orphan := contractorPane("abc002", "")

	previous := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = previous })
	twoEngines := map[string]string{} // tty → the shell's pid
	mark := func(pane string) {
		out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_tty}\t#{pane_pid}").Output()
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(out))
		twoEngines[f[0]] = f[1]
	}
	readAgentProcesses = func(tty string) ([]agentProcess, error) {
		if root := twoEngines[tty]; root != "" {
			return parseAgentProcesses(root + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + root + " 2 2 Sun Nov 1 12:00:00 2026 claude\n3 " + root + " 2 2 Sun Nov 1 12:00:00 2026 codex\n"), nil
		}
		return previous(tty)
	}
	mark(shell)

	call := phoneAccessWire(t, phone)
	refusals := func(messages []remote.Message, pane string) []remote.Message {
		var found []remote.Message
		for _, r := range messages {
			if r.Type == "sub_result" && r.Pane == pane {
				found = append(found, r)
			}
			if r.Type == "out" && r.Pane == pane {
				t.Fatal("refused pane sent a frame", r)
			}
		}
		return found
	}
	text := func(pane, rule string) string {
		return "session " + pane + " refused: " + rule + "; inspect with ptln remote access"
	}
	for _, tc := range []struct{ name, pane, rule, logged string }{
		{"access off", off, "phone access is off for this session", "phone access is off for codex:off"},
		// A pane that does not exist reads exactly like one that is off.
		{"no such pane", "%987", "phone access is off for this session", "no such pane"},
		{"split beside a conversation", split(on), "no pane record", "did not record this exact pane"},
		{"split beside a contractor", split(owned), "no pane record", "no running contractor is recorded"},
		{"contractor owner off", owned, "its owner is not included", "contractor abc001: phone access is off for its owner codex:off"},
		{"contractor owner unknown", orphan, "its owner is not included", "contractor abc002: no conversation is recorded as owning it"},
		{"two engines in one shell", shell, "ambiguous shell", "more than one engine"},
	} {
		got := refusals(call(remote.Message{Type: "sub", ID: tc.name, Pane: tc.pane, Mode: "focus"}), tc.pane)
		// The phone is sent the rule and nothing else: no engine, id, title or contractor name.
		if len(got) != 1 || got[0].Status != "refused" || got[0].Data != nil || got[0].Reason != text(tc.pane, tc.rule) {
			t.Fatal(tc.name, got)
		}
		// The detail, with ids, is on the computer.
		if !strings.Contains(phoneRefusalLog(t), tc.logged) {
			t.Fatal(tc.name, "not logged:", phoneRefusalLog(t))
		}
		for i := 0; i < 2; i++ {
			if again := refusals(call(), tc.pane); len(again) != 0 {
				t.Fatal(tc.name, "refused again", again)
			}
		}
	}

	// A stream that was being served: the cause arrives later and ends it the same way.
	streaming := false
	for _, r := range call(remote.Message{Type: "sub", ID: "live", Pane: live, Mode: "focus"}) {
		streaming = streaming || r.Type == "out" && r.Pane == live
	}
	if !streaming {
		t.Fatal("included shell sent no screen")
	}
	mark(live)
	var got []remote.Message
	for i := 0; i < 5 && len(got) == 0; i++ {
		got = refusals(call(), live)
	}
	if len(got) != 1 || got[0].Status != "refused" || !strings.Contains(got[0].Reason, "ambiguous shell") {
		t.Fatal(got)
	}
	for i := 0; i < 3; i++ {
		if again := refusals(call(), live); len(again) != 0 {
			t.Fatal("refused again", again)
		}
	}
}
