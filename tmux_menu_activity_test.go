package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fixture histories, a line per event, in the shapes Claude Code and codex write.

func jsonLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func claudeUser(text string) string {
	return jsonLine(map[string]any{"type": "user", "promptSource": "user", "message": map[string]any{"role": "user", "content": text}})
}

func claudeCall(msg, id, tool string, tokens int, input map[string]any) string {
	return jsonLine(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "id": msg, "usage": map[string]any{"output_tokens": tokens},
		"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}}}})
}

func claudeText(msg, text string, tokens int) string {
	return jsonLine(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "id": msg, "usage": map[string]any{"output_tokens": tokens},
		"content": []any{map[string]any{"type": "text", "text": text}}}})
}

func claudeResult(id string, result any) string {
	return jsonLine(map[string]any{"type": "user", "toolUseResult": result, "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "output that is never shown"}}}})
}

func codexItem(payload map[string]any) string {
	return jsonLine(map[string]any{"type": "response_item", "payload": payload})
}

func codexUser(text string) string {
	return codexItem(map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}})
}

func codexTokens(output int) string {
	return jsonLine(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": map[string]any{"output_tokens": output}}}})
}

// historyFile writes a history and returns the session it belongs to.
func historyFile(t *testing.T, tool string, lines ...string) aiSession {
	t.Helper()
	path := filepath.Join(t.TempDir(), "11111111-2222-3333-4444-555555555555.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return aiSession{Tool: tool, ID: "s", storePath: path}
}

const secretText = "PRIVATE-CONTENT"

// The row's words for each engine, from fixture histories: a command and a file's name are the
// only things named, and the generic form (a session in a boundary) names nothing.
func TestMenuActivityVocabulary(t *testing.T) {
	prompt := claudeUser("please fix it " + secretText)
	for _, c := range []struct {
		name, tool    string
		lines         []string
		want, generic string
	}{
		{"claude command in flight", "claude", []string{prompt,
			claudeCall("m1", "t1", "Bash", 40, map[string]any{"command": "go test ./...", "description": secretText})},
			"Running: go test ./...", "Running a command"},
		{"claude edit in flight", "claude", []string{prompt,
			claudeCall("m1", "t1", "Bash", 40, map[string]any{"command": "ls"}), claudeResult("t1", nil),
			claudeCall("m2", "t2", "Edit", 60, map[string]any{"file_path": "/work/acme/auth.go", "old_string": secretText, "new_string": secretText})},
			"Editing auth.go", "Editing a file"},
		{"claude write and read", "claude", []string{prompt,
			claudeCall("m1", "t1", "Write", 40, map[string]any{"content": secretText, "file_path": "/work/acme/notes.md"})},
			"Writing notes.md", "Writing a file"},
		{"claude read", "claude", []string{prompt, claudeCall("m1", "t1", "Read", 40, map[string]any{"file_path": "/work/acme/main.go"})},
			"Reading main.go", "Reading a file"},
		{"claude search names no pattern", "claude", []string{prompt, claudeCall("m1", "t1", "Grep", 40, map[string]any{"pattern": secretText})},
			"Searching", "Searching"},
		{"claude web names no address", "claude", []string{prompt, claudeCall("m1", "t1", "WebFetch", 40, map[string]any{"url": "https://example.com/" + secretText})},
			"Browsing the web", "Browsing the web"},
		{"claude subagent", "claude", []string{prompt, claudeCall("m1", "t1", "Agent", 40, map[string]any{"description": secretText, "prompt": secretText})},
			"Delegating to a subagent", "Delegating to a subagent"},
		{"claude other tool by name", "claude", []string{prompt, claudeCall("m1", "t1", "mcp__acme__search", 40, map[string]any{"query": secretText})},
			"Using acme search", "Using a tool"},
		{"claude between tools: counts and tokens", "claude", []string{claudeUser("earlier"), claudeCall("m0", "t0", "Bash", 9000, map[string]any{"command": "ls"}), claudeResult("t0", nil), prompt,
			claudeCall("m1", "t1", "Bash", 500, map[string]any{"command": "ls"}), claudeResult("t1", nil),
			claudeCall("m2", "t2", "Read", 300, map[string]any{"file_path": "/a"}),
			claudeCall("m2", "t3", "Read", 734, map[string]any{"file_path": "/b"}), claudeResult("t2", nil), claudeResult("t3", nil)},
			"3 tools · 1.2k tok", "3 tools · 1.2k tok"},
		{"claude answering", "claude", []string{prompt, claudeText("m1", "Here is "+secretText, 20)}, "Responding…", "Responding…"},
		{"codex command in flight", "codex", []string{codexUser(secretText), codexTokens(100),
			codexItem(map[string]any{"type": "function_call", "name": "shell", "call_id": "c1", "arguments": `{"command":["bash","-lc","make check"]}`})},
			"Running: bash -lc make check", "Running a command"},
		{"codex scripted command in flight", "codex", []string{codexUser(secretText),
			codexItem(map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "c1", "input": `await tools.exec_command({cmd:"go vet ./..."})`})},
			"Running: go vet ./...", "Running a command"},
		{"codex between tools: counts and tokens", "codex", []string{codexTokens(1000), codexUser(secretText),
			codexItem(map[string]any{"type": "function_call", "name": "shell", "call_id": "c1", "arguments": `{"command":["ls"]}`}),
			codexItem(map[string]any{"type": "function_call_output", "call_id": "c1", "output": "ok"}), codexTokens(1300)},
			"1 tool · 300 tok", "1 tool · 300 tok"},
	} {
		act, ok := menuActivity(historyFile(t, c.tool, c.lines...))
		if !ok {
			t.Errorf("%s: nothing read", c.name)
			continue
		}
		if got := act.words(false); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got := act.words(true); got != c.generic {
			t.Errorf("%s in a boundary: %q, want %q", c.name, got, c.generic)
		}
		if strings.Contains(act.words(false)+act.words(true), secretText) {
			t.Errorf("%s: the row shows a prompt, a file's contents or an argument", c.name)
		}
	}
	// An engine with no reader, and a file that is not there, say nothing: the row keeps today's text.
	if _, ok := menuActivity(aiSession{Tool: "gemini", storePath: "/nowhere"}); ok {
		t.Error("gemini has no reader and something was read")
	}
	if _, ok := menuActivity(aiSession{Tool: "claude", storePath: filepath.Join(t.TempDir(), "gone.jsonl")}); ok {
		t.Error("a missing history was read")
	}
}

// opencode's turn comes from its store, through the phone's reader.
func TestMenuActivityOpencode(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts,
		ocMessage("ses_a", "msg_1", "user", 1, map[string]any{"text": secretText, "files": []any{}, "agents": []any{}}),
		ocMessage("ses_a", "msg_2", "assistant", 2, map[string]any{"content": []any{}, "finish": "tool-calls"}),
		ocPartRow("ses_a", "msg_2", 0, "tool", ocTool("shell", "completed", map[string]any{"command": "ls"})),
		ocPartRow("ses_a", "msg_2", 1, "tool", ocTool("write", "running", map[string]any{"content": secretText, "path": "/repo/jobs.go"})),
	)
	sqliteFixture(t, opencodeDB(home), stmts...)
	act, ok := menuActivity(aiSession{Tool: "opencode", ID: "ses_a", storePath: opencodeDB(home)})
	if got := act.words(false); !ok || got != "Writing jobs.go" || act.words(true) != "Writing a file" || act.tools != 2 {
		t.Fatalf("%q ok=%v %+v", got, ok, act)
	}
}

// A file whose size and time are unchanged is not read again, and a long command is cut.
func TestMenuActivityCachedAndCut(t *testing.T) {
	s := historyFile(t, "claude", claudeUser("go"), claudeCall("m1", "t1", "Bash", 1, map[string]any{"command": "aaaa " + strings.Repeat("long ", 40)}))
	fi, _ := os.Stat(s.storePath)
	first, _ := menuActivity(s)
	if w := first.words(false); !strings.HasSuffix(w, "…") || len([]rune(w)) > len("Running: ")+menuActivityTarget {
		t.Errorf("the command was not cut: %q", w)
	}
	// Same size, same time, other contents: the answer held is given.
	b, _ := os.ReadFile(s.storePath)
	if err := os.WriteFile(s.storePath, []byte(strings.Replace(string(b), "aaaa", "bbbb", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(s.storePath, fi.ModTime(), fi.ModTime())
	if again, _ := menuActivity(s); again.target != first.target {
		t.Error("an unchanged file was read again")
	}
	_ = os.Chtimes(s.storePath, fi.ModTime().Add(time.Second), fi.ModTime().Add(time.Second))
	if changed, _ := menuActivity(s); !strings.HasPrefix(changed.target, "bbbb") {
		t.Error("a changed file was not read again")
	}
}

// A session in a boundary is told in generic words: no command, no file, no description, and not
// the watcher's reading of its last tool call either.
func TestMenuActivityBoundaryIsGeneric(t *testing.T) {
	s := historyFile(t, "claude", claudeUser("go"), claudeCall("m1", "t1", "Bash", 1, map[string]any{"command": "cat " + secretText}))
	it := tmuxMenuItem{paneID: "%1", sessKey: "k1"}
	contractors := []*contractor{{ID: "c1", Parent: "pane:%1", Role: "builder", State: "running", Loop: "acme-loop", Title: secretText}}
	open := menuActivityState(it, menuSessionState{status: "active", detail: "Ebbing"}, &s, "running cat "+secretText, contractors, time.Now())
	if open.detail != "Running: cat "+secretText || len(open.subs) != 1 || !strings.Contains(open.subs[0].desc, "acme-loop") {
		t.Errorf("outside a boundary: %+v", open)
	}
	in := menuActivityState(it, menuSessionState{status: "active", detail: "Ebbing", bound: boundaryMark{in: true}}, &s, "running cat "+secretText, contractors, time.Now())
	if in.detail != "Running a command" || len(in.subs) != 1 || in.subs[0] != (menuSub{kind: "builder", state: "working"}) {
		t.Errorf("in a boundary: %+v", in)
	}
	// With no history the engine's own word from its screen stays, and the watcher's reading does not.
	if bare := menuActivityState(it, menuSessionState{status: "active", detail: "Ebbing", bound: boundaryMark{in: true}}, nil, "running cat "+secretText, nil, time.Now()); bare.detail != "Ebbing" {
		t.Errorf("in a boundary with no history: %q", bare.detail)
	}
	if bare := menuActivityState(it, menuSessionState{status: "active", detail: "Ebbing"}, nil, "running make", nil, time.Now()); bare.detail != "running make" {
		t.Errorf("outside with no history: %q", bare.detail)
	}
	// A session that is not working keeps its row as it was.
	if idle := menuActivityState(it, menuSessionState{status: "waiting"}, &s, "", nil, time.Now()); idle.detail != "" {
		t.Errorf("a waiting session was given an activity: %q", idle.detail)
	}
}

// What the activity and the handed-off work add to one refresh of ten working sessions, each
// with a 4 MB history and 300 subagent records of which three are working: the first read, and
// a refresh with nothing changed. The bounds are loose (a loaded machine); the log has the times.
func TestMenuActivityRefreshCost(t *testing.T) {
	var sessions []aiSession
	var filler []string
	for i := 0; len(strings.Join(filler, "\n")) < 4<<20; i++ {
		id := fmt.Sprint("t", i)
		filler = append(filler, claudeCall("m"+id, id, "Bash", 50, map[string]any{"command": "go test ./... " + strings.Repeat("x", 2000)}), claudeResult(id, nil))
	}
	for range 10 {
		s := historyFile(t, "claude", append(append([]string{claudeUser("go")}, filler...), claudeCall("last", "open", "Edit", 80, map[string]any{"file_path": "/work/acme/auth.go"}))...)
		for j := range 300 {
			meta, age := `{"description":"done","requestShape":"background","finished":true}`, time.Hour
			if j < 3 {
				meta, age = `{"description":"working","requestShape":"background"}`, time.Second
			}
			subagentRecord(t, s.storePath, fmt.Sprint("a", j), meta, age)
		}
		sessions = append(sessions, s)
	}
	refresh := func() time.Duration {
		start := time.Now()
		for i := range sessions {
			state := menuActivityState(tmuxMenuItem{paneID: fmt.Sprint("%", i)}, menuSessionState{status: "active"}, &sessions[i], "", nil, time.Now())
			if state.detail != "Editing auth.go" || len(state.subs) != 3 {
				t.Fatalf("session %d: %q, %d subagents", i, state.detail, len(state.subs))
			}
		}
		return time.Since(start)
	}
	first, again := refresh(), refresh()
	t.Logf("10 sessions: first read %v, unchanged refresh %v", first, again)
	if first > 2*time.Second || again > 500*time.Millisecond {
		t.Errorf("a refresh of 10 sessions took %v, then %v unchanged", first, again)
	}
}
