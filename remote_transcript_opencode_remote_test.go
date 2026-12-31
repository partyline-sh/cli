package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// ocPaneProcess makes the pane's process look like a shell running the given opencode command.
func ocPaneProcess(t *testing.T, pane string, child int, argv string) {
	t.Helper()
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	processes := parseAgentProcesses(fmt.Sprintf("%s 0 1 %d Tue Dec 1 09:00:00 2026 zsh\n%d %s %d %d Tue Dec 1 09:00:05 2026 %s\n", root, child, child, root, child, child, argv))
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	readAgentProcesses = func(string) ([]agentProcess, error) { return processes, nil }
	agentObservations.Lock()
	agentObservations.entries = map[string]agentObservation{}
	agentObservations.Unlock()
}

func ocSessionRow(t *testing.T, pane string) map[string]string {
	t.Helper()
	rows, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.([]map[string]string) {
		if row["pane"] == pane {
			return row
		}
	}
	t.Fatalf("pane %s is not in the inventory", pane)
	return nil
}

// From the phone's request to the answer, for an opencode pane: the row says a conversation can
// be read, the indexed topic and the older unindexed one both carry it, and a page can be asked
// for. No engine runs: the pane holds sleep, and the process list is given. Phone access is off
// until the session is turned on, as for every other engine.
func TestRemoteTranscriptOpencodePane(t *testing.T) {
	tmuxTestServer(t, "ptln-test-remote-transcript-opencode")
	freshTranscriptCache(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts, ocSession("session_v2", "ses_mine", "", "/work/app", time.Now().Add(-time.Hour), false),
		ocSession("session_v2", "ses_other", "", "/work/app", time.Now().Add(-time.Hour), false))
	stmts = append(stmts, ocTurns("ses_mine", 0, 4)...)
	stmts = append(stmts, ocMessage("ses_other", "msg_x", "user", 1, map[string]any{"text": "another pane's conversation"}))
	sqliteFixture(t, opencodeDB(home), stmts...)

	for name, spec := range map[string]Spec{
		"started by ptln new, which records no engine": {Key: "new-opencode-1", Argv: []string{"opencode"}},
		"started with the engine recorded":             {Key: "ses_mine", Engine: "opencode", Argv: []string{"opencode", "--session", "ses_mine"}},
	} {
		pane := openTagged(t, spec)
		ocPaneProcess(t, pane, 4000001, "opencode --session ses_mine")
		if spec.Engine == "" {
			// A shell that runs opencode has no stable id to turn on (detectedSessionID knows the
			// resume forms of claude and codex only), so phone access stays off for it: the
			// phone is not shown the pane at all.
			rows, err := remoteSnapshot("sessions", "focus")
			if err != nil || strings.Contains(fmt.Sprint(rows), pane) {
				t.Fatalf("%s: a pane that cannot be turned on is listed: %v %v", name, rows, err)
			}
			continue
		}
		// Before it is turned on the row is not sent at all, so neither is whether its
		// conversation could be read (transcriptCapability).
		if rows, err := remoteSnapshot("sessions", "focus"); err != nil || strings.Contains(fmt.Sprint(rows), pane) || strings.Contains(fmt.Sprint(rows), "transcriptReader") {
			t.Fatalf("%s: a session that is not on is listed: %v %v", name, rows, err)
		}
		chooseRemoteAccess(t, "opencode:"+spec.Key)
		row := ocSessionRow(t, pane)
		if row["engine"] != "opencode" || row["transcriptReader"] != "true" {
			t.Fatalf("%s: row %v", name, row)
		}
		peers := transcriptPeers{}
		data, err := peers.snapshot("phone", "transcript:"+pane, true)
		view, ok := data.(transcriptView)
		if err != nil || !ok || view.Total != 4 || view.Target != row["agentTarget"] || view.Entries[3].Text != "turn 3" {
			t.Fatalf("%s: indexed %+v %v", name, data, err)
		}
		state, target, err := paneTranscriptState(pane, true)
		if err != nil || target != row["agentTarget"] {
			t.Fatalf("%s: state %v %q", name, err, target)
		}
		if page, err := state.page(2); err != nil || len(page) != 2 || page[1].Text != "turn 1" {
			t.Fatalf("%s: page %v %v", name, page, err)
		}
		legacy, err := remoteSnapshot("transcript:"+pane, "focus")
		if err != nil || !strings.Contains(fmt.Sprintf("%+v", legacy), "turn 3") || strings.Contains(fmt.Sprintf("%+v", legacy), "another pane") {
			t.Fatalf("%s: unindexed %+v %v", name, legacy, err)
		}

		// The same pane now holds an opencode that names no session: there is nothing to show,
		// and it is not shown the other conversations in the store.
		ocPaneProcess(t, pane, 4000002, "opencode --continue")
		row = ocSessionRow(t, pane)
		data, err = peers.snapshot("phone", "transcript:"+pane, true)
		if view, ok := data.(transcriptView); err != nil || ok && (len(view.Entries) != 0 || view.Total != 0) {
			t.Fatalf("%s: unidentified pane got %+v %v", name, data, err)
		}
		if legacy, err = remoteSnapshot("transcript:"+pane, "focus"); err != nil || strings.Contains(fmt.Sprintf("%+v", legacy), "turn") {
			t.Fatalf("%s: unidentified pane, unindexed: %+v %v", name, legacy, err)
		}
		if row["transcriptReader"] != "true" {
			t.Fatalf("%s: row %v", name, row)
		}
	}
}
