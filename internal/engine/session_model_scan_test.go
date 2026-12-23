package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSessionModelDoesNotGuess(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"model":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		program string
		argv    []string
		doubt   string
	}{
		{"claude", []string{"claude", "--system-prompt", "--model", "--resume", "id1"}, "--model follows --system-prompt, which may take it as its value"},
		{"gemini", []string{"gemini", "--include-directories", "-mono"}, "-mono may be -m with its value attached"},
		{"codex", []string{"codex", "-mother"}, "-mother may be -m with its value attached"},
		{"codex", []string{"codex", "-m"}, "-m has no value"},
		{"codex", []string{"codex", "-m", "--", "x"}, "-m has no value"},
		{"codex", []string{"codex", "-m", "bad;id"}, `-m is followed by "bad;id", which is not a model id`},
		{"codex", []string{"codex", "-c", `model="other"`}, "config override model"},
		{"codex", []string{"codex", "--config=model_provider=acme"}, "config override model_provider"},
		{"codex", []string{"codex", "-c", "model_providers.acme.base_url=x"}, "config override model_providers.acme.base_url"},
		{"codex", []string{"codex", "--profile", "work"}, "--profile"},
		{"codex", []string{"codex", "-p", "work"}, "-p"},
		{"codex", []string{"codex", "--oss"}, "--oss"},
		{"claude", []string{"claude", "--settings", `{"model":"other"}`}, "--settings with a model"},
		{"claude", []string{"claude", "--settings", settings}, "--settings with a model"},
		{"claude", []string{"claude", "--settings", "/nonexistent/settings.json"}, "--settings file that cannot be read: /nonexistent/settings.json"},
		{"claude", []string{"claude", "--fallback-model", "other"}, "--fallback-model"},
		// a short flag with its value attached
		{"codex", []string{"codex", "-cmodel=other"}, "config override model"},
		{"codex", []string{"codex", "-cmodel_provider=acme"}, "config override model_provider"},
		{"codex", []string{"codex", "-c=model=other"}, "config override model"},
		{"codex", []string{"codex", "-pwork"}, "-p"},
		{"codex", []string{"codex", "--remote", "ws://127.0.0.1:1"}, "--remote"},
		{"codex", []string{"codex", "--local-provider=acme"}, "--local-provider"},
		// settings that choose the model through the session's environment
		{"claude", []string{"claude", "--settings", `{"env":{"ANTHROPIC_MODEL":"other"}}`}, "--settings that sets ANTHROPIC_MODEL"},
		{"claude", []string{"claude", "--settings", `{"env":{"ANTHROPIC_SMALL_FAST_MODEL":"other"}}`}, "--settings that sets ANTHROPIC_SMALL_FAST_MODEL"},
		{"claude", []string{"claude", "--settings", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1"}}`}, "--settings that sets ANTHROPIC_BASE_URL"},
		{"claude", []string{"claude", `--settings={"model":"other"}`}, "--settings with a model"},
		{"claude", []string{"claude", "--settings", `{"env":`}, "--settings that cannot be parsed"},
		{"claude", []string{"claude", "--agent", "reviewer"}, "--agent"},
		{"claude", []string{"claude", "--agents", `{"r":{"model":"other"}}`}, "--agents"},
		{"opencode", []string{"opencode", "--agent", "build"}, "--agent"},
		{"opencode", []string{"opencode", "--agent=build"}, "--agent"},
		{"agy", []string{"agy", "--agent", "x"}, "--agent"},
		{"prime-agent", []string{"prime-agent", "--provider", "acme"}, "--provider"},
		{"prime-agent", []string{"prime-agent", "--models", "a,b"}, "--models"},
	} {
		in := append([]string(nil), tc.argv...)
		if got := UnmanagedModel(tc.program, tc.argv); got != tc.doubt {
			t.Errorf("UnmanagedModel(%v) = %q, want %q", tc.argv, got, tc.doubt)
		}
		if m, ok := ArgvModel(tc.program, tc.argv); ok {
			t.Errorf("ArgvModel(%v) = %q: a doubtful argv has no model partyline can vouch for", tc.argv, m)
		}
		got, err := WithSessionModel(tc.program, tc.argv, "acme/secure-large")
		engine, _ := ForProgram(tc.program)
		want := "--model acme/secure-large cannot be set for " + engine.Name + ": its command already sets a model in a way partyline cannot manage (" + tc.doubt + ")"
		if err == nil || err.Error() != want || got != nil {
			t.Errorf("WithSessionModel(%v) = %v, %v; want error %q", tc.argv, got, err, want)
		}
		if !reflect.DeepEqual(tc.argv, in) {
			t.Errorf("argv was modified: %v", tc.argv)
		}
	}
	if got := UnmanagedModel("codex", []string{"codex", "-m", "a", "--model=b"}); got != "two model flags that disagree: a and b" {
		t.Errorf("disagreeing flags: %q", got)
	}
	// partyline's own wiring and ordinary flags are not doubt
	for _, argv := range [][]string{
		{"claude", "--model", "opus", "--resume", "id1", "--settings", `{"hooks":{}}`, "--permission-mode", "plan"},
		{"codex", "resume", "id1", "-m", "gpt-5", "--add-dir", "/c", "-c", "mcp_servers.partyline.tool_timeout_sec=86400", "-c", "model_reasoning_effort=high"},
		{"codex", "--", "-make tests pass"},
		{"codex", "-cfoo=1", "-c", "model_reasoning_effort=high"},
		{"claude", "--settings", `{"env":{"EDITOR":"vi"}}`},
		{"gemini", "--approval-mode", "yolo", "--include-directories", "/a"},
		{"opencode"},
	} {
		if got := UnmanagedModel(argv[0], argv); got != "" {
			t.Errorf("UnmanagedModel(%v) = %q, want none", argv, got)
		}
	}
}

func TestSettingsPathIsReadFromTheSessionFolder(t *testing.T) {
	session := t.TempDir()
	if err := os.WriteFile(filepath.Join(session, "s.json"), []byte(`{"hooks":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "s.json"), []byte(`{"model":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(elsewhere) // ptln's own folder holds a different s.json
	argv := []string{"claude", "--settings", "s.json"}
	if got := UnmanagedModelIn(session, "claude", argv); got != "" {
		t.Errorf("read from ptln's folder, not the session's: %q", got)
	}
	got, err := WithSessionModelIn(session, "claude", argv, "opus")
	if want := []string{"claude", "--model", "opus", "--settings", "s.json"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("WithSessionModelIn = %v, %v; want %v", got, err, want)
	}
	if m, ok := ArgvModelIn(session, "claude", got); !ok || m != "opus" {
		t.Errorf("ArgvModelIn = %q, %v", m, ok)
	}
	if got := UnmanagedModelIn(elsewhere, "claude", argv); got != "--settings with a model" {
		t.Errorf("the other folder's file: %q", got)
	}
	missing := UnmanagedModelIn(session, "claude", []string{"claude", "--settings", "none.json"})
	if want := "--settings file that cannot be read: " + filepath.Join(session, "none.json"); missing != want {
		t.Errorf("missing file: %q, want %q", missing, want)
	}
}

func TestUnmanagedModelSaysWhenItCannotTell(t *testing.T) {
	for program, want := range map[string]string{
		"goose": "unknown: partyline has no list of the ways goose can be given a model",
		"llm":   "unknown: partyline has no list of the ways llm can be given a model",
		"vim":   "unknown: vim is not an engine partyline knows",
	} {
		if got := UnmanagedModel(program, []string{program}); got != want || !strings.HasPrefix(got, ModelUnknown) {
			t.Errorf("UnmanagedModel(%s) = %q, want %q", program, got, want)
		}
	}
	for _, name := range Names() {
		spec, _ := Lookup(name)
		if (spec.ModelElsewhere == nil) != (len(spec.ModelFlags) == 0) {
			t.Errorf("%s: an engine partyline can set a model for must list the other ways it can be set", name)
		}
		if len(spec.ModelFlags) > 0 {
			if got := UnmanagedModel(name, []string{spec.Bin}); got != "" {
				t.Errorf("UnmanagedModel(%s) with no flags = %q", name, got)
			}
		}
	}
}

func TestArgvModel(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want string
		ok   bool
	}{
		{[]string{"codex", "-m", "gpt-5", "--full-auto"}, "gpt-5", true},
		{[]string{"codex", "--full-auto", "--model=gpt-5"}, "gpt-5", true},
		{[]string{"codex", "resume", "id1", "-m", "gpt-5"}, "gpt-5", true},
		{[]string{"claude", "--continue", "--model", "opus"}, "opus", true},
		{[]string{"agy", "--model", "m1", "--conversation", "id1"}, "m1", true},
		{[]string{"codex", "-m", "a", "-m", "a"}, "a", true},
		{[]string{"codex", "-m", "a", "-m", "b"}, "", false},
		{[]string{"codex", "--full-auto"}, "", false},
		{[]string{"codex", "--", "-m", "gpt-5"}, "", false},
		{[]string{"claude", "-m", "opus"}, "", false},
		{[]string{"goose", "--model", "x"}, "", false},
		{[]string{"vim", "--model", "x"}, "", false},
	} {
		if got, ok := ArgvModel(tc.argv[0], tc.argv); got != tc.want || ok != tc.ok {
			t.Errorf("ArgvModel(%v) = %q, %v; want %q, %v", tc.argv, got, ok, tc.want, tc.ok)
		}
	}
}
