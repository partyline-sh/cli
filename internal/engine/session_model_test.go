package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The argv each engine is started on for a chosen model, new and resumed. The resume argv are the

// ones the session adapters in package main build; the flag and its place were read from each

// CLI's --help.

func TestSessionModelArgvPerEngine(t *testing.T) {
	const m = "acme/secure-large"
	for _, tc := range []struct {
		name, program string
		argv, want    []string
	}{
		{"claude new", "claude", []string{"claude"}, []string{"claude", "--model", m}},
		{"claude resume", "claude", []string{"claude", "--resume", "id1"}, []string{"claude", "--model", m, "--resume", "id1"}},
		{"claude continue with settings", "claude", []string{"claude", "--continue", "--settings", "{}"}, []string{"claude", "--model", m, "--continue", "--settings", "{}"}},
		{"codex new", "codex", []string{"codex"}, []string{"codex", "-m", m}},
		{"codex new with flags", "codex", []string{"codex", "--full-auto"}, []string{"codex", "-m", m, "--full-auto"}},
		{"codex resume", "codex", []string{"codex", "resume", "id1", "--add-dir", "/c"}, []string{"codex", "resume", "id1", "-m", m, "--add-dir", "/c"}},
		{"gemini new", "gemini", []string{"gemini"}, []string{"gemini", "-m", m}},
		{"gemini resume", "gemini", []string{"gemini", "--resume", "id1"}, []string{"gemini", "-m", m, "--resume", "id1"}},
		{"opencode new", "opencode", []string{"opencode"}, []string{"opencode", "-m", m}},
		{"opencode resume", "opencode", []string{"opencode", "--session", "id1"}, []string{"opencode", "-m", m, "--session", "id1"}},
		{"antigravity new", "antigravity", []string{"agy"}, []string{"agy", "--model", m}},
		{"antigravity resume, by program name", "agy", []string{"agy", "--conversation", "id1"}, []string{"agy", "--model", m, "--conversation", "id1"}},
		{"prime-agent new", "prime-agent", []string{"prime-agent"}, []string{"prime-agent", "--model", m}},
		{"no argv yet", "opencode", nil, []string{"opencode", "-m", m}},
		{"program given as a path", "/opt/bin/codex", []string{"/opt/bin/codex"}, []string{"/opt/bin/codex", "-m", m}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := append([]string(nil), tc.argv...)
			got, err := WithSessionModel(tc.program, tc.argv, m)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("WithSessionModel(%v) = %v, %v; want %v", tc.argv, got, err, tc.want)
			}
			if !reflect.DeepEqual(tc.argv, in) {
				t.Errorf("the caller's argv was modified: %v", tc.argv)
			}
			again, _ := WithSessionModel(tc.program, got, m)
			if !reflect.DeepEqual(again, got) {
				t.Errorf("not idempotent: %v then %v", got, again)
			}
		})
	}
}

// One model per argv: an earlier model flag in a managed spelling goes, and the asked-for model stays.

func TestSessionModelReplacesAnEarlierChoice(t *testing.T) {
	for _, tc := range []struct {
		program    string
		argv, want []string
	}{
		{"codex", []string{"codex", "-m", "other", "--full-auto"}, []string{"codex", "-m", "acme/secure-large", "--full-auto"}},
		{"codex", []string{"codex", "--full-auto", "--model=other", "--model", "other"}, []string{"codex", "-m", "acme/secure-large", "--full-auto"}},
		{"claude", []string{"claude", "--resume", "id1", "--model", "other"}, []string{"claude", "--model", "acme/secure-large", "--resume", "id1"}},
		{"gemini", []string{"gemini", "--approval-mode", "yolo", "-m", "other"}, []string{"gemini", "-m", "acme/secure-large", "--approval-mode", "yolo"}},
		// claude has no -m: one that is there is not a model flag and is left alone
		{"claude", []string{"claude", "-m", "x"}, []string{"claude", "--model", "acme/secure-large", "-m", "x"}},
		// nothing after `--` is an option: the prompt keeps every word, and the flag goes before it
		{"codex", []string{"codex", "--", "-make tests pass", "-m", "x"}, []string{"codex", "-m", "acme/secure-large", "--", "-make tests pass", "-m", "x"}},
		{"claude", []string{"claude", "--resume", "id1", "--", "--model", "x"}, []string{"claude", "--model", "acme/secure-large", "--resume", "id1", "--", "--model", "x"}},
	} {
		got, err := WithSessionModel(tc.program, tc.argv, "acme/secure-large")
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("WithSessionModel(%v) = %v, %v; want %v", tc.argv, got, err, tc.want)
		}
	}
}

// A word that might set a model, in a place partyline cannot be sure of, is never rewritten: the

// argv is refused when a model is being set, and reported by UnmanagedModel otherwise.

// A relative --settings path is the session's, not ptln's: it is read from the session's folder,

// so the answer does not depend on where ptln happened to be started.

// "Looked and found none" and "cannot tell" are different answers.

// The model an argv's own flags name, for the spellings partyline writes and removes.

func TestSessionModelRefusals(t *testing.T) {
	const rule = "a model id is ASCII letters, digits and . _ : / @ + = - [ ] only, starting with a letter or digit"
	long := strings.Repeat("a", 201)
	for _, tc := range []struct{ program, model, want string }{
		{"opencode", "", `--model needs a model id, and it was empty`},
		{"opencode", "-x", `--model "-x" is not a model id: character 1 is '-' (U+002D); ` + rule},
		{"opencode", "--model", `--model "--model" is not a model id: character 1 is '-' (U+002D); ` + rule},
		{"claude", "opus 4", `--model "opus 4" is not a model id: character 5 is ' ' (U+0020); ` + rule},
		{"claude", "a\tb", `--model "a\tb" is not a model id: character 2 is '\t' (U+0009); ` + rule},
		{"claude", "a\x1bb", `--model "a\x1bb" is not a model id: character 2 is '\x1b' (U+001B); ` + rule},
		// tmux reads a trailing ; as the end of a command
		{"opencode", "acme/secure-large;", `--model "acme/secure-large;" is not a model id: character 18 is ';' (U+003B); ` + rule},
		{"opencode", "x;kill-server", `--model "x;kill-server" is not a model id: character 2 is ';' (U+003B); ` + rule},
		// invisible characters: two ids that look the same on screen
		{"opencode", "acme/secure\u200b-large", `--model "acme/secure\u200b-large" is not a model id: character 12 is '\u200b' (U+200B); ` + rule},
		{"opencode", "\ufeffacme", `--model "\ufeffacme" is not a model id: character 1 is '\ufeff' (U+FEFF); ` + rule},
		{"opencode", "acme\u202egral", `--model "acme\u202egral" is not a model id: character 5 is '\u202e' (U+202E); ` + rule},
		{"opencode", "acmé", `--model "acmé" is not a model id: character 4 is 'é' (U+00E9); ` + rule},
		{"opencode", "ab\xffc", `--model "ab\xffc" is not a model id: byte 3 is not valid UTF-8; ` + rule},
		{"opencode", "a$b", `--model "a$b" is not a model id: character 2 is '$' (U+0024); ` + rule},
		{"opencode", "a#b", `--model "a#b" is not a model id: character 2 is '#' (U+0023); ` + rule},
		{"opencode", `a"b`, `--model "a\"b" is not a model id: character 2 is '"' (U+0022); ` + rule},
		{"opencode", "a'b", `--model "a'b" is not a model id: character 2 is '\'' (U+0027); ` + rule},
		{"opencode", "a`b", "--model \"a`b\" is not a model id: character 2 is '`' (U+0060); " + rule},
		{"opencode", `a\b`, `--model "a\\b" is not a model id: character 2 is '\\' (U+005C); ` + rule},
		{"opencode", "[1m]", `--model "[1m]" is not a model id: character 1 is '[' (U+005B); ` + rule},
		{"opencode", long, `--model is not a model id: it is 201 characters long and the limit is 200`},
		{"goose", "acme/secure-large", `--model is not available for goose: partyline has no confirmed model flag for its interactive session, so choose the model inside goose`},
		{"llm", "acme/secure-large", `--model is not available for llm: partyline has no confirmed model flag for its interactive session, so choose the model inside llm`},
		{"vim", "acme/secure-large", `--model: "vim" is not an engine partyline knows`},
	} {
		got, err := WithSessionModel(tc.program, []string{tc.program}, tc.model)
		if err == nil || err.Error() != tc.want || got != nil {
			t.Errorf("WithSessionModel(%s, %q) = %v, %v; want error %q", tc.program, tc.model, got, err, tc.want)
		}
	}
	for _, ok := range []string{"a", "opus", "gpt-5.1", "acme/secure-large", "provider/model:tag", "org/model@2026-01-01", "a+b=c", "sonnet[1m]", "opus[1m]", strings.Repeat("a", 200)} {
		if err := ValidateModel(ok); err != nil {
			t.Errorf("ValidateModel(%q) refused: %v", ok, err)
		}
	}
}

// Every engine either has a model flag read from its help or refuses; a new engine cannot be

// added without deciding which.

func TestEveryEngineDeclaresItsSessionModelFlag(t *testing.T) {
	refuses := map[string]bool{"goose": true, "llm": true}
	for _, name := range Names() {
		spec, _ := Lookup(name)
		if got := len(spec.ModelFlags) == 0; got != refuses[name] {
			t.Errorf("%s: ModelFlags = %v, refuses = %v", name, spec.ModelFlags, refuses[name])
		}
	}
}

// fakeEngine puts a shell script named like an engine's program first on PATH.

func fakeEngine(t *testing.T, bin, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in engine is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, bin), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestOpencodeIsAskedForItsModels(t *testing.T) {
	fakeEngine(t, "opencode", `[ "$1" = models ] && [ $# = 1 ] && printf 'acme/secure-large\nacme/secure-small\n'`)
	got := ListModelsWithin("opencode", 5*time.Second)
	if want := []string{"acme/secure-large", "acme/secure-small"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListModelsWithin(opencode) = %v, want %v", got, want)
	}
}

// A listing that does not come back in time reads as "could not ask", and the caller gets its

// answer at the limit instead of when the engine finishes.

func TestASlowModelListingIsAbandoned(t *testing.T) {
	fakeEngine(t, "opencode", `sleep 20; echo acme/secure-large`)
	start := time.Now()
	got := ListModelsWithin("opencode", 150*time.Millisecond)
	if took := time.Since(start); got != nil || took > 5*time.Second {
		t.Fatalf("ListModelsWithin = %v after %v; want nil soon after the 150ms limit", got, took)
	}
}

func TestAFailingModelListingSaysNothing(t *testing.T) {
	fakeEngine(t, "opencode", `echo acme/secure-large; exit 3`)
	if got := ListModelsWithin("opencode", 5*time.Second); got != nil {
		t.Fatalf("a failed listing returned %v", got)
	}
}
