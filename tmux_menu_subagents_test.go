package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// subagentRecord writes one subagent's history and record beside the session's file.
func subagentRecord(t *testing.T, store, id, meta string, age time.Duration) {
	t.Helper()
	dir := filepath.Join(strings.TrimSuffix(store, ".jsonl"), "subagents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(dir, "agent-"+id+".jsonl")
	for path, body := range map[string]string{history: "{}\n", filepath.Join(dir, "agent-"+id+".meta.json"): meta} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(-age)
	_ = os.Chtimes(history, at, at)
}

// Claude Code's subagents: one with no finished mark is working; a record from before the mark
// existed counts only while its history is being written; a finished one does not.
func TestClaudeSubagentsFromTheirRecords(t *testing.T) {
	s := historyFile(t, "claude", claudeUser("go"))
	subagentRecord(t, s.storePath, "a1", `{"description":"Audit the token flow","requestShape":"background"}`, time.Second)
	subagentRecord(t, s.storePath, "a2", `{"description":"Done already","requestShape":"background","finished":true}`, time.Second)
	subagentRecord(t, s.storePath, "a3", `{"description":"Quiet for a while","requestShape":"foreground"}`, 10*time.Minute)
	subagentRecord(t, s.storePath, "a4", `{"description":"Old record, still writing"}`, time.Second)
	subagentRecord(t, s.storePath, "a5", `{"description":"Old record, gone quiet"}`, 10*time.Minute)
	subagentRecord(t, s.storePath, "a6", `{"description":"Abandoned","requestShape":"background"}`, 2*time.Hour)
	subagentRecord(t, s.storePath, "a7", `not json`, time.Second)
	var got []string
	for _, sub := range claudeSubagents(s.storePath, time.Now()) {
		got = append(got, sub.kind+":"+sub.desc+":"+sub.state)
	}
	want := "subagent:Audit the token flow:working|subagent:Quiet for a while:working|subagent:Old record, still writing:working"
	if strings.Join(got, "|") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
	if subs := claudeSubagents(filepath.Join(t.TempDir(), "none.jsonl"), time.Now()); subs != nil {
		t.Errorf("a session with no subagents folder: %v", subs)
	}
}

// A background command starts where a tool result names its task and ends at the task's notice.
func TestClaudeBackgroundCommands(t *testing.T) {
	start := []string{claudeUser("go"),
		claudeCall("m1", "t1", "Bash", 5, map[string]any{"command": "npm run dev", "run_in_background": true}),
		claudeResult("t1", map[string]any{"backgroundTaskId": "bash_1"})}
	act, _ := menuActivity(historyFile(t, "claude", start...))
	if len(act.background) != 1 || act.background[0] != (menuSub{kind: "command", desc: "npm run dev", state: "working"}) {
		t.Fatalf("running: %+v", act.background)
	}
	notice := jsonLine(map[string]any{"type": "queue-operation", "operation": "enqueue",
		"content": "<task-notification><task-id>bash_1</task-id><status>completed</status></task-notification>"})
	if act, _ := menuActivity(historyFile(t, "claude", append(start, notice)...)); len(act.background) != 0 {
		t.Fatalf("finished: %+v", act.background)
	}
}

// A loop's agents belong to the session whose loop they serve, by its pane or its key.
func TestContractorsUnderTheirSession(t *testing.T) {
	all := []*contractor{
		{ID: "c1", Parent: "pane:%7", Role: "builder", State: "running", Loop: "acme-api", Title: "step 2"},
		{ID: "c2", Parent: "key-7", Role: "reviewer", State: "running", Title: "round 1"},
		{ID: "c3", Parent: "pane:%7", Role: "reviewer", State: "done", Title: "round 0"},
		{ID: "c4", Parent: "pane:%8", Role: "builder", State: "running", Title: "another session's"},
	}
	subs := contractorSubs(tmuxMenuItem{paneID: "%7", sessKey: "key-7"}, all)
	if fmt.Sprint(subs) != "[{builder acme-api · step 2 working} {reviewer round 1 working}]" {
		t.Errorf("%v", subs)
	}
	if subs := contractorSubs(tmuxMenuItem{paneID: "%9"}, all); len(subs) != 0 {
		t.Errorf("a session with no loop: %v", subs)
	}
}

// A subagent's record is a small regular file: a link to something else, and a file too large to
// be one, are not read.
func TestSubagentRecordsAreSmallRegularFiles(t *testing.T) {
	s := historyFile(t, "claude", claudeUser("go"))
	dir := filepath.Join(strings.TrimSuffix(s.storePath, ".jsonl"), "subagents")
	subagentRecord(t, s.storePath, "ok", `{"description":"A real one","requestShape":"background"}`, time.Second)
	subagentRecord(t, s.storePath, "big", `{"description":"Too large","requestShape":"background","pad":"`+strings.Repeat("x", subMetaMax)+`"}`, time.Second)
	subagentRecord(t, s.storePath, "link", `{}`, time.Second)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(elsewhere, []byte(`{"description":"Read through a link","requestShape":"background"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "agent-link.meta.json")
	_ = os.Remove(link)
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Skip(err)
	}
	// And a history that is itself a link is not a subagent's.
	subagentRecord(t, s.storePath, "hist", `{"description":"Linked history","requestShape":"background"}`, time.Second)
	hist := filepath.Join(dir, "agent-hist.jsonl")
	_ = os.Remove(hist)
	if err := os.Symlink(elsewhere, hist); err != nil {
		t.Skip(err)
	}
	subs := claudeSubagents(s.storePath, time.Now())
	if len(subs) != 1 || subs[0].desc != "A real one" {
		t.Errorf("%+v", subs)
	}
}
