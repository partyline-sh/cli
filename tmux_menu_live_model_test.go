package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeHistory(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The session in the bug report: opened on one model, switched to another with /model.
func TestLatestTranscriptModelIsTheNewestOne(t *testing.T) {
	path := writeHistory(t,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-8","content":"a"}}`,
		`{"type":"user","message":{"role":"user","content":"/model"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-fable-5-2","content":"b"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"<synthetic>","content":"interrupted"}}`,
		`{"type":"user","message":{"role":"user","content":"a \"model\" question"}}`,
	)
	if got := latestTranscriptModel(aiSession{Tool: "claude", storePath: path}); got != "claude-fable-5-2" {
		t.Fatalf("model = %q, want the newest real one, claude-fable-5-2", got)
	}
}

func TestLatestTranscriptModelReadsCodexTurnContext(t *testing.T) {
	path := writeHistory(t,
		`{"type":"turn_context","payload":{"model":"gpt-6.1"}}`,
		`{"type":"response_item","payload":{"role":"assistant","content":"x"}}`,
		`{"type":"turn_context","payload":{"model":"gpt-6.2-astra"}}`,
		`{"type":"event_msg","payload":{"type":"token_count"}}`,
	)
	if got := latestTranscriptModel(aiSession{Tool: "codex", storePath: path}); got != "gpt-6.2-astra" {
		t.Fatalf("model = %q, want gpt-6.2-astra", got)
	}
}

// A tail filled by one oversized tool result has no model line in the first window.
func TestLatestTranscriptModelLooksPastAnOversizedLine(t *testing.T) {
	path := writeHistory(t,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-opus-5-5","content":"a"}}`,
		`{"type":"user","message":{"role":"user","content":"`+strings.Repeat("x", modelTail+1024)+`"}}`,
	)
	if got := latestTranscriptModel(aiSession{Tool: "claude", storePath: path}); got != "claude-opus-5-5" {
		t.Fatalf("model = %q, want claude-opus-5-5 from before the oversized line", got)
	}
}

func TestLatestTranscriptModelUnknown(t *testing.T) {
	for name, s := range map[string]aiSession{
		"no file":      {Tool: "claude", storePath: filepath.Join(t.TempDir(), "missing.jsonl")},
		"no model":     {Tool: "claude", storePath: writeHistory(t, `{"type":"user","message":{"role":"user","content":"hi"}}`)},
		"other engine": {Tool: "gemini", storePath: writeHistory(t, `{"type":"assistant","message":{"model":"x"}}`)},
	} {
		if got := latestTranscriptModel(s); got != "" {
			t.Errorf("%s: model = %q, want none", name, got)
		}
	}
}

func TestMenuModelNameShortensAnyClaudeFamily(t *testing.T) {
	for model, want := range map[string]string{
		"claude-fable-5-2":           "fable 5.2",
		"claude-opus-4-8":            "opus 4.8",
		"claude-opus-5":              "opus 5",
		"claude-sonnet-5-5-20261001": "sonnet 5.5",
		"opus-4-7":                   "opus 4.7",
		"gpt-6.2-astra":              "gpt-6.2-astra",
	} {
		if got := menuModelName(tmuxMenuItem{model: model, engine: "x"}); got != want {
			t.Errorf("menuModelName(%q) = %q, want %q", model, got, want)
		}
	}
	if got := menuModelName(tmuxMenuItem{engine: "codex"}); got != "codex" {
		t.Errorf("no model: %q, want the engine name", got)
	}
}

// The live model replaces the one the tab was opened with; an unknown one leaves it alone.
func TestApplyMenuStatusesPrefersTheLiveModel(t *testing.T) {
	items := []tmuxMenuItem{
		{paneID: "%1", model: "claude-opus-4-8"},
		{paneID: "%2", model: "claude-opus-4-7"},
	}
	applyMenuStatuses(items, menuStatuses{"%1": {status: "idle", model: "claude-fable-5-2"}, "%2": {status: "idle"}})
	if items[0].model != "claude-fable-5-2" || items[1].model != "claude-opus-4-7" {
		t.Fatalf("models = %q, %q", items[0].model, items[1].model)
	}
}

func TestParseSessionPanesKeepsTheSessionID(t *testing.T) {
	kept, _ := parseSessionPanes([]string{"%5\t5\tPartyline\t11\t1\tspec\t\tclaude.exe\t/tmp/x\t3ab9111a-a373-4c2c-9c2a-9a944a80b880"})
	if len(kept) != 1 || kept[0].key != "3ab9111a-a373-4c2c-9c2a-9a944a80b880" || kept[0].dir != "/tmp/x" {
		t.Fatalf("kept = %+v", kept)
	}
	if commandEngine("claude.exe") != "claude" || commandEngine("codex") != "codex" || commandEngine("zsh") != "" {
		t.Fatal("commandEngine")
	}
}
