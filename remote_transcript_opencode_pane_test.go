package main

import (
	"fmt"
	"testing"
	"time"
)

func ocSession(table, id, parent, dir string, created time.Time, archived bool) string {
	p, a := "NULL", "NULL"
	if parent != "" {
		p = sqlText(parent)
	}
	if archived {
		a = "1"
	}
	return fmt.Sprintf(`INSERT INTO %s VALUES ('%s', %s, '%s', 'title', %d, %d, %s)`, table, id, p, dir, created.UnixMilli(), created.Add(time.Hour).UnixMilli(), a)
}

func TestOpencodeTranscriptIdentifiesPaneSession(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	home, empty := t.TempDir(), t.TempDir()
	stmts := append(append([]string{}, ocSchemaV1...), ocSchemaV2...)
	stmts = append(stmts,
		// Every one of these was written to after the pane started; only some were made by it.
		ocSession("session_v2", "ses_before", "", "/work/app", start.Add(-time.Hour), false),
		ocSession("session_v2", "ses_fresh", "", "/work/app", start.Add(time.Minute), false),
		ocSession("session_v2", "ses_child", "ses_fresh", "/work/app", start.Add(2*time.Minute), false),
		ocSession("session_v2", "ses_archived", "", "/work/app", start.Add(3*time.Minute), true),
		ocSession("session_v2", "ses_elsewhere", "", "/work/other", start.Add(time.Minute), false),
		ocSession("session_v2", "ses_two_a", "", "/work/two", start.Add(time.Minute), false),
		ocSession("session_v2", "ses_two_b", "", "/work/two", start.Add(2*time.Minute), false),
		// One session in both generations is one session.
		ocSession("session", "ses_both", "", "/work/both", start.Add(time.Minute), false),
		ocSession("session_v2", "ses_both", "", "/work/both", start.Add(time.Minute), false),
		ocSession("session", "ses_v1", "", "/work/old", start.Add(time.Minute), false),
	)
	sqliteFixture(t, opencodeDB(home), stmts...)
	homes := []string{empty, home}
	for _, tc := range []struct {
		name, cwd, want string
		argv            []string
	}{
		{"the one session made in the folder since the start", "/work/app", "ses_fresh", []string{"opencode"}},
		{"the same, behind a symlink-free clean path", "/work/app/", "ses_fresh", []string{"opencode", "--model", "acme/secure-large"}},
		{"named on the command line", "/work/other", "ses_before", []string{"opencode", "--session", "ses_before"}},
		{"named with -s", "", "ses_child", []string{"opencode", "-s", "ses_child"}},
		{"named with =", "", "ses_archived", []string{"opencode", "--session=ses_archived"}},
		{"a fork of a named session is a new one", "/work/app", "ses_fresh", []string{"opencode", "--session", "ses_before", "--fork"}},
		{"a session only continued is not evidence", "/work/elder", "", []string{"opencode", "--continue"}},
		{"two made in the folder", "/work/two", "", []string{"opencode"}},
		{"none made in the folder", "/work/none", "", []string{"opencode"}},
		{"both generations hold it", "/work/both", "ses_both", []string{"opencode"}},
		{"only opencode 1 holds it", "/work/old", "ses_v1", []string{"opencode"}},
		{"a named session the store does not have", "/work/app", "", []string{"opencode", "--session", "ses_gone"}},
		{"a name that is not an id", "/work/app", "", []string{"opencode", "--session", "x' OR '1'='1"}},
		{"no folder known", "", "", []string{"opencode"}},
	} {
		agent := &detectedAgent{engine: "opencode", process: agentProcess{started: start, argv: tc.argv}}
		path, session, reason := opencodeIdentify(agent, tc.cwd, homes)
		if session != tc.want || (session == "") != (reason != "") || (session != "") != (path == opencodeDB(home)) {
			t.Errorf("%s: got %q in %q (%s), want %q", tc.name, session, path, reason, tc.want)
		}
	}
	// A session written to since the start but made before it is another pane's, or an old one.
	sqliteFixture(t, opencodeDB(home), ocSession("session_v2", "ses_elder", "", "/work/elder", start.Add(-time.Hour), false))
	agent := &detectedAgent{engine: "opencode", process: agentProcess{started: start, argv: []string{"opencode"}}}
	if _, session, reason := opencodeIdentify(agent, "/work/elder", homes); session != "" || reason == "" {
		t.Fatalf("an older session in the folder was shown: %q", session)
	}
	// The same id in two stores names no single conversation.
	sqliteFixture(t, opencodeDB(empty), append(append([]string{}, ocSchemaV2...), ocSession("session_v2", "ses_before", "", "/x", start, false))...)
	agent.process.argv = []string{"opencode", "--session", "ses_before"}
	if _, session, _ := opencodeIdentify(agent, "", homes); session != "" {
		t.Fatalf("an id in two stores was shown: %q", session)
	}
}

// A pane whose session cannot be identified has no conversation. It is never given the
// conversation of another session in the same store, however recent.
func TestOpencodeTranscriptUnidentifiedPaneHasNoConversation(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	start := time.Now().Add(-time.Minute)
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts, ocSession("session_v2", "ses_mine", "", "/work/app", start.Add(-time.Hour), false),
		ocMessage("ses_mine", "msg_1", "user", 1, map[string]any{"text": "the only conversation in the store"}))
	sqliteFixture(t, opencodeDB(home), stmts...)

	// Started with no id, and its folder cannot be read (no such process).
	agent := &detectedAgent{engine: "opencode", process: agentProcess{pid: -1, started: start, argv: []string{"opencode", "--continue"}}}
	if state, reason := opencodeAgentState(agent); state != nil || reason == "" {
		t.Fatalf("unidentified pane got a conversation: %+v", state)
	}
	// The same process naming its session gets that session's conversation.
	agent.process.argv = []string{"opencode", "--session", "ses_mine"}
	state, reason := opencodeAgentState(agent)
	if state == nil || ocTexts(state.entries) != "user:the only conversation in the store" {
		t.Fatalf("named session: %+v %s", state, reason)
	}
}
