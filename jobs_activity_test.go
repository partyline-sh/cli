package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"partyline.sh/partyline/internal/jobs"
)

func parseJobsActivityFixture(engine, fixture string) ([]jobs.Activity, jobs.ActivitySummary) {
	var all []jobs.Activity
	var summary jobs.ActivitySummary
	for _, line := range strings.Split(fixture, "\n") {
		entries, usage := jobs.ParseActivity(engine, []byte(line), time.Unix(10, 0))
		summary.Observe(entries, usage)
		all = append(all, entries...)
	}
	return all, summary
}

func TestJobsActivityParseCodex(t *testing.T) {
	fixture := `{"type":"thread.started","thread_id":"thread-1"}
{"type":"turn.started"}
{"type":"item.started","item":{"id":"item_0","type":"command_execution","command":"/bin/zsh -lc 'go test ./...'","aggregated_output":"","status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_0","type":"command_execution","command":"/bin/zsh -lc 'go test ./...'","aggregated_output":"PRIVATE OUTPUT","exit_code":0,"status":"completed"}}
{"type":"item.started","item":{"id":"item_1","type":"web_search","action":{"type":"search","query":"Go events"}}}
{"type":"item.completed","item":{"id":"item_1","type":"web_search","action":{"type":"search","query":"Go events"}}}
{"type":"item.completed","item":{"id":"item_2","type":"web_search","action":{"type":"open_page","url":"https://example.com/docs?q=private#part"}}}
{"type":"item.completed","item":{"id":"item_3","type":"web_search","action":{"type":"find_in_page","url":"https://example.com/docs","pattern":"events"}}}
{"type":"item.completed","item":{"id":"item_4","type":"agent_message","text":"Checked the events.\nDetails omitted"}}
{"type":"turn.completed","usage":{"input_tokens":120,"cached_input_tokens":50,"output_tokens":23}}
{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}
{"type":"turn.completed"}
{"type":"future.event","text":"ignored"}
{not json}`
	entries, summary := parseJobsActivityFixture("codex", fixture)
	var got []string
	for _, e := range entries {
		got = append(got, e.Kind+":"+e.Text)
		if !e.At.Equal(time.Unix(10, 0)) {
			t.Fatal(e.At)
		}
	}
	want := []string{"turn:started", "command:/bin/zsh -lc 'go test ./...'", "search:Go events", "open:example.com/docs", "find:events", "message:Checked the events.", "turn:completed", "turn:completed", "turn:completed"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	if summary.Searches != 1 || summary.PagesOpened != 1 || summary.Commands != 1 || summary.Messages != 1 || summary.Tokens == nil || *summary.Tokens != (jobs.TokenUsage{Input: 80, CacheRead: 50, Output: 25}) || summary.Tokens.AllInput() != 130 || !summary.LastActivity.Equal(time.Unix(10, 0)) {
		t.Fatalf("%+v", summary)
	}
	_, absent := parseJobsActivityFixture("codex", `{"type":"turn.completed"}`)
	if absent.Tokens != nil {
		t.Fatal("invented usage")
	}
}

func TestJobsActivityParseClaude(t *testing.T) {
	entries, summary := parseJobsActivityFixture("claude", `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"WebSearch","input":{"query":"Go streams"}},{"type":"tool_use","name":"WebFetch","input":{"url":"https://example.org/a?secret=yes"}},{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}},{"type":"text","text":"Done\nprivate second line"},{"type":"tool_use","name":"Read","input":{"path":"secret"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"FILE CONTENT"}]}}
{"type":"result","result":"ignored"}`)
	want := []string{"search:Go streams", "open:example.org/a", "command:go test ./...", "message:Done"}
	var got []string
	for _, e := range entries {
		got = append(got, e.Kind+":"+e.Text)
	}
	if !reflect.DeepEqual(got, want) || summary.Searches != 1 || summary.PagesOpened != 1 || summary.Commands != 1 || summary.Messages != 1 || summary.Tokens != nil {
		t.Fatal(got, summary)
	}
}

func TestJobsActivitySanitise(t *testing.T) {
	token := "run-secret-token-123456"
	cases := []struct{ kind, text, want string }{
		{"command_execution", "\x1b[31mecho\x1b[0m\n\r\t hi\x1b]0;secret title\x07", "echo hi"},
		{"command_execution", strings.Repeat("x", 80) + " sk-secret-token-beyond-cut", strings.Repeat("x", 80)},
		{"command_execution", "echo " + token, "echo [redacted]"},
		{"command_execution", strings.Repeat("x", 75) + token, strings.Repeat("x", 75) + "[reda"},
		{"command_execution", "TOKEN=environment-secret go test", "[redacted assignment] go test"},
		{"agent_message", strings.Repeat("界", 140), strings.Repeat("界", 120)},
		{"agent_message", "first\nsecond", "first"},
		{"agent_message", "first\rsecond", "first"},
		{"command_execution", "echo\x1bPprivate payload\x1b\\ hi", "echo hi"},
		{"agent_message", "token " + token + " env-secret-value", "token [redacted] [redacted]"},
	}
	for _, tc := range cases {
		field := "text"
		typ := "item.completed"
		if tc.kind == "command_execution" {
			field = "command"
			typ = "item.started"
		}
		line, _ := json.Marshal(map[string]any{"type": typ, "item": map[string]string{"type": tc.kind, field: tc.text}})
		entries, _ := jobs.ParseActivity("codex", line, time.Now(), token, "env-secret-value")
		if len(entries) != 1 || entries[0].Text != tc.want || !utf8.ValidString(entries[0].Text) {
			t.Fatalf("%q => %+v want %q", tc.text, entries, tc.want)
		}
	}
	entries, _ := jobs.ParseActivity("codex", []byte(`{"type":"item.completed","item":{"type":"web_search","action":{"type":"open_page","url":"https://user:password@example.com/path?q=secret#fragment"}}}`), time.Now())
	if len(entries) != 1 || entries[0].Text != "example.com/path" {
		t.Fatal(entries)
	}
}

func TestJobsActivityBound(t *testing.T) {
	dir := t.TempDir()
	w := &jobsActivityWriter{log: io.Discard, dir: dir, engine: "codex"}
	for i := 0; i < 600; i++ {
		line := fmt.Sprintf("{\"type\":\"item.started\",\"item\":{\"type\":\"command_execution\",\"command\":\"command %d\"}}\n", i)
		// Exercise arbitrary write boundaries.
		_, err := w.Write([]byte(line[:13]))
		jobsTestOK(t, err)
		_, err = w.Write([]byte(line[13:]))
		jobsTestOK(t, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	jobsTestOK(t, err)
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != 500 {
		t.Fatal(len(lines))
	}
	for i, line := range lines {
		var entry jobs.Activity
		jobsTestOK(t, json.Unmarshal(line, &entry))
		if entry.Text != fmt.Sprintf("command %d", i+100) {
			t.Fatal(entry)
		}
	}
	var summary jobs.ActivitySummary
	jobsTestOK(t, readJobsJSON(filepath.Join(dir, "activity-summary.json"), &summary))
	if summary.Commands != 600 || summary.LastActivity.IsZero() {
		t.Fatal(summary)
	}
}

func TestJobsActivityLive(t *testing.T) {
	script := `printf '%s\n' '{"type":"turn.started"}'
sleep 0.5
printf '%s\n' '{"type":"item.started","item":{"type":"command_execution","command":"go test ./..."}}'
sleep 1
printf '{"type":"item.completed","item":{"type":"agent_message","text":"token %s"}}\n' "$PTLN_JOB_TOKEN"
printf '%s\n' '{"type":"item.started","item":{"type":"command_execution","command":"stderr must not count"}}' >&2
` + jobsRunnerSuccess
	f := newJobsRunnerFixture(t, script)
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	path := filepath.Join(f.r.store.Dir(run.JobID, run.ID), "activity.jsonl")
	var first int
	grew := false
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		data, _ := os.ReadFile(path)
		count := bytes.Count(data, []byte("\n"))
		if count > 0 && first == 0 {
			first = count
		}
		if count > first && first > 0 {
			grew = true
			current, e := f.r.Get(run.ID)
			jobsTestOK(t, e)
			if current.State != jobs.Running {
				t.Fatal("feed did not grow during run", current.State)
			}
			var out bytes.Buffer
			(&jobsCLI{out: &out}).show(current)
			if !strings.Contains(out.String(), "Last activity:") || !strings.Contains(out.String(), "ago") {
				t.Fatal(out.String())
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if first == 0 || !grew {
		t.Fatal("no live activity")
	}
	run = jobsRunnerWait(t, f.r, run.ID)
	var summary jobs.ActivitySummary
	jobsTestOK(t, readJobsJSON(filepath.Join(filepath.Dir(path), "activity-summary.json"), &summary))
	if summary.Commands != 1 || summary.Messages != 1 {
		t.Fatal(summary)
	}
	var launch jobsLaunch
	jobsTestOK(t, readJobsJSON(filepath.Join(filepath.Dir(path), "launch.json"), &launch))
	data, err := os.ReadFile(path)
	jobsTestOK(t, err)
	if bytes.Contains(data, []byte(launch.Token)) || bytes.Contains(data, []byte("stderr must not count")) {
		t.Fatal("secret or stderr stored")
	}
}

func TestJobsActivityPhases(t *testing.T) {
	for _, stateNotify := range []bool{false, true} {
		t.Run(fmt.Sprint(stateNotify), func(t *testing.T) {
			f := newJobsRunnerFixture(t, jobsRunnerSuccess)
			if stateNotify {
				f.d.Job.State = true
				f.d.Job.Notify = []string{"slack"}
				jobsTestOK(t, f.r.approvals.Approve(f.d))
			}
			run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
			jobsTestOK(t, err)
			run = jobsRunnerWait(t, f.r, run.ID)
			want := []string{"worktree", "engine", "validate", "memory", "deliver"}
			if run.State != jobs.Succeeded || len(run.Phases) != len(want) {
				t.Fatalf("%+v", run)
			}
			for i, p := range run.Phases {
				if p.Name != want[i] || p.StartedAt.IsZero() || p.EndedAt.IsZero() || p.EndedAt.Before(p.StartedAt) {
					t.Fatal(run.Phases)
				}
				if i > 0 && !run.Phases[i-1].EndedAt.Equal(p.StartedAt) {
					t.Fatal("phase gap", run.Phases)
				}
				note := ""
				if !stateNotify && i >= 3 {
					note = "skipped"
				}
				if p.Note != note {
					t.Fatal(p)
				}
			}
			if !run.Phases[4].EndedAt.Equal(run.Ended) {
				t.Fatal("phase end differs from run end")
			}
		})
	}
	t.Run("setup failure", func(t *testing.T) {
		f := newJobsRunnerFixture(t, jobsRunnerSuccess)
		jobsTestWrite(t, filepath.Join(f.r.base(), "worktrees"), "blocks worktree directory")
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Failed || len(run.Phases) != 1 || run.Phases[0].Name != "worktree" || run.Phases[0].EndedAt.IsZero() || !run.Phases[0].EndedAt.Equal(run.Ended) {
			t.Fatalf("%+v", run)
		}
	})
}

func TestJobsActivityFailureIsolation(t *testing.T) {
	var log bytes.Buffer
	w := &jobsActivityWriter{log: &log, dir: filepath.Join(t.TempDir(), "absent"), engine: "codex"}
	input := strings.Repeat("x", jobsActivityLineLimit+1) + "\n{bad}\n" + `{"type":"turn.started"}`
	n, err := w.Write([]byte(input))
	jobsTestOK(t, err)
	w.flush()
	if n != len(input) || log.String() != input || len(w.entries) != 1 {
		t.Fatal("telemetry changed output or failed parsing recovery")
	}
}

func TestJobsActivitySearchQueries(t *testing.T) {
	for _, action := range []string{`"query":"one"`, `"queries":["one","two"]`} {
		line := `{"type":"item.completed","item":{"type":"web_search","action":{"type":"search",` + action + `}}}`
		entries, _ := jobs.ParseActivity("codex", []byte(line), time.Now())
		want := "one"
		if strings.Contains(action, "queries") {
			want = "one; two"
		}
		if len(entries) != 1 || entries[0].Text != want {
			t.Fatal(entries)
		}
	}
}

func TestJobsActivityOriginalCommandCut(t *testing.T) {
	line, _ := json.Marshal(map[string]any{"type": "item.started", "item": map[string]string{"type": "command_execution", "command": strings.Repeat("a", 80) + " later-secret"}})
	entries, _ := jobs.ParseActivity("codex", line, time.Now(), strings.Repeat("a", 80))
	if len(entries) != 1 || entries[0].Text != "[redacted]" {
		t.Fatal(entries)
	}
}

func TestJobsActivityBackgroundStdout(t *testing.T) {
	f := newJobsRunnerFixture(t, `sleep 30 &
printf '%s' "$!" > "$PTLN_JOB_RESULT_DIR/child.pid"
`+jobsRunnerSuccess)
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	defer func() {
		if pid, err := os.ReadFile(filepath.Join(run.ResultDir, "child.pid")); err == nil {
			_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
		}
	}()
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded {
		t.Fatalf("background stdout prevented completion: %+v", run)
	}
}
