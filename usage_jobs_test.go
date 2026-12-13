package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

// jobRunFixture writes a finished job run started at the given local hour of 2026-03-02, with the
// given launch arguments, and returns its directory.
func (f *usageFixture) jobRunFixture(job, run, engine, hour string, args ...string) string {
	f.t.Helper()
	dir := filepath.Join(f.home, ".partyline", "jobs", "runs", job+"-0123456789ab", run)
	f.write(filepath.Join(dir, "run.json"), `{"id":"`+run+`","job":"local:/work/gamma#`+job+`","state":"succeeded","started":"2026-03-02T`+hour+`:00:00-07:00","ended":"2026-03-02T`+hour+`:20:00-07:00"}`)
	launch, _ := json.Marshal(map[string]any{"engine": engine, "repo": "/work/gamma", "args": args})
	f.write(filepath.Join(dir, "launch.json"), string(launch))
	return dir
}

// record runs an engine's output through the job runner's own activity writer, which writes the
// run's activity summary.
func (f *usageFixture) record(dir, engine string, stream []byte) jobs.ActivitySummary {
	f.t.Helper()
	w := &jobsActivityWriter{log: io.Discard, dir: dir, engine: engine}
	if _, err := w.Write(stream); err != nil {
		f.t.Fatal(err)
	}
	w.flush()
	var s jobs.ActivitySummary
	b, err := os.ReadFile(filepath.Join(dir, "activity-summary.json"))
	if err != nil || json.Unmarshal(b, &s) != nil {
		f.t.Fatalf("no activity summary: %v", err)
	}
	return s
}

func TestJobRunsRecordModelAndCachedTokens(t *testing.T) {
	f := newUsageFixture(t)
	want := func(t *testing.T, got, want map[string]usageTokens) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("rows:\n got %+v\nwant %+v", got, want)
		}
	}

	// A Claude job run: its stream's final result has the model and the four classes. The result
	// line is there twice; the run still records it once.
	stream, err := os.ReadFile("testdata/builder-claude-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(stream), []byte("\n"))
	result := lines[len(lines)-1]
	var shape struct {
		Type  string `json:"type"`
		Usage struct {
			In    int64 `json:"input_tokens"`
			Out   int64 `json:"output_tokens"`
			Read  int64 `json:"cache_read_input_tokens"`
			Write int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
		ModelUsage map[string]json.RawMessage `json:"modelUsage"`
	}
	_ = json.Unmarshal(result, &shape)
	var claudeModel string
	for name := range shape.ModelUsage {
		claudeModel = name
	}
	if shape.Type != "result" || len(shape.ModelUsage) != 1 || shape.Usage.Read == 0 || shape.Usage.Write == 0 {
		t.Fatalf("fixture: the stream's last line is not a result with cache tokens: %+v", shape)
	}
	claude := usageTokens{Input: shape.Usage.In, CacheWrite: shape.Usage.Write, CacheRead: shape.Usage.Read, Output: shape.Usage.Out}
	dir := f.jobRunFixture("digest", "run1", "claude", "09", "claude", "-p", "--output-format", "stream-json")
	sum := f.record(dir, "claude", append(append(stream, result...), '\n'))
	if sum.Tokens == nil || *sum.Tokens != (jobs.TokenUsage{Input: claude.Input, Output: claude.Output, CacheRead: claude.CacheRead, CacheWrite: claude.CacheWrite, Model: claudeModel}) {
		t.Fatalf("the Claude run recorded %+v; want %+v under %s, once", sum.Tokens, claude, claudeModel)
	}

	// A Codex job run with cached input, over two turns: cached input is in the cached class.
	// Codex's output names no model, so the row's model is the one it was launched with.
	dir = f.jobRunFixture("sweep", "run1", "codex", "10", "codex", "exec", "--model", "acme/coder", "-")
	sum = f.record(dir, "codex", []byte(`{"type":"turn.completed","usage":{"input_tokens":1000,"cached_input_tokens":800,"output_tokens":50}}`+"\n"+
		`{"type":"turn.completed","usage":{"input_tokens":500,"cached_input_tokens":100,"output_tokens":30}}`+"\n"))
	if sum.Tokens == nil || *sum.Tokens != (jobs.TokenUsage{Input: 600, Output: 80, CacheRead: 900}) {
		t.Fatalf("the Codex run recorded %+v", sum.Tokens)
	}

	// Two records written before this: input and output only. One names its model in its launch
	// arguments, one does not. And a finished run whose record holds no tokens at all.
	dir = f.jobRunFixture("legacy", "run1", "codex", "11", "codex", "exec", "-m", "acme/coder-mini", "-")
	f.write(filepath.Join(dir, "activity-summary.json"), `{"commands":3,"tokens":{"input_tokens":800,"output_tokens":90}}`)
	dir = f.jobRunFixture("legacy", "run2", "codex", "12", "codex", "exec", "-")
	f.write(filepath.Join(dir, "activity-summary.json"), `{"commands":1,"tokens":{"input_tokens":70,"output_tokens":7}}`)
	dir = f.jobRunFixture("silent", "run1", "claude", "13", "claude", "-p")
	f.write(filepath.Join(dir, "activity-summary.json"), `{"commands":2,"messages":1}`)

	for range 2 { // the second report reads nothing new and says the same
		want(t, f.rows("model"), map[string]usageTokens{
			claudeModel:          claude,
			"acme/coder":         {Input: 600, CacheRead: 900, Output: 80},
			"acme/coder-mini":    {Input: 800, Output: 90},
			usageJobModelUnknown: {Input: 70, Output: 7},
		})
	}
	total := usageTokens{}
	for _, tok := range []usageTokens{claude, {Input: 600, CacheRead: 900, Output: 80}, {Input: 800, Output: 90}, {Input: 70, Output: 7}} {
		total.add(tok)
	}
	want(t, f.rows("kind"), map[string]usageTokens{"job": total})

	rep := f.report("session", 7)
	rows := map[string]usageLine{}
	for _, l := range rep.Rows {
		rows[l.Key] = l
	}
	if l := rows["job local:/work/gamma#legacy"]; l.Tokens != (usageTokens{Input: 870, Output: 97}) || l.Unreported != 0 {
		t.Errorf("the old records did not keep their totals: %+v", l)
	}
	if l := rows["job local:/work/gamma#silent"]; l.Tokens != (usageTokens{}) || l.Unreported != 1 || rep.Unreported != 1 {
		t.Errorf("a run with no tokens recorded is not shown as not reported: %+v (report %d)", l, rep.Unreported)
	}
	var text bytes.Buffer
	usagePrint(&text, rep)
	if !strings.Contains(text.String(), "1 run: tokens not reported") {
		t.Errorf("the text does not say tokens not reported:\n%s", text.String())
	}
	var model bytes.Buffer
	usagePrint(&model, f.report("model", 7))
	if !strings.Contains(model.String(), usageJobModelUnknown) || strings.Contains(model.String(), "unknown") {
		t.Errorf("a job run with no model is not shown as %q:\n%s", usageJobModelUnknown, model.String())
	}
}
