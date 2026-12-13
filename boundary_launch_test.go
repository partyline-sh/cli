package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// secureBoundary declares the brief's boundary on a fresh directory and returns its path.
func secureBoundary(t *testing.T, engines ...string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: engines, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	return dir
}

func refusal(t *testing.T, sp Spec) string {
	t.Helper()
	before := sp
	err := boundaryAllowsLaunch(&sp)
	if err == nil {
		t.Fatalf("%+v was allowed", before)
	}
	if !reflect.DeepEqual(sp, before) {
		t.Fatalf("a refused launch was changed: %+v", sp)
	}
	return err.Error()
}

// Each refusal, from a declared boundary, word for word: what was refused, the rule, and the
// command that shows the rule.
func TestBoundaryRefusesWhatItDoesNotList(t *testing.T) {
	dir := secureBoundary(t, "opencode", "claude", "goose")
	show := ". `ptln boundary check " + dir + "` shows the boundary"
	only := "the boundary " + dir + " allows only the model acme/secure-*"

	// Two settings files at the same relative path: the one in the session's folder sets a model,
	// the one in ptln's own folder does not. The session's is the one that counts.
	here := t.TempDir()
	t.Chdir(here)
	for path, body := range map[string]string{filepath.Join(dir, "s.json"): `{"model":"other/large"}`, filepath.Join(here, "s.json"): `{}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		sp   Spec
		want string
	}{
		{"an engine not listed", Spec{Label: "codex · work", Argv: []string{"codex"}, Dir: dir},
			`not starting "codex · work": the boundary ` + dir + ` allows only the engines opencode, claude, goose, and codex is not one of them` + show},
		{"a model that matches no pattern", Spec{Label: "opencode · work", Argv: []string{"opencode", "-m", "other/large"}, Dir: dir, LaunchModel: "other/large"},
			`not starting "opencode · work": ` + only + `, and other/large matches none of them` + show},
		{"a pattern is the whole id", Spec{Key: "ses_1", Argv: []string{"opencode", "--model", "acme/secure"}, Dir: dir},
			`not starting session ses_1: ` + only + `, and acme/secure matches none of them` + show},
		{"a model set where partyline cannot read it", Spec{Label: "opencode · work", Argv: []string{"opencode", "--agent", "build"}, Dir: dir},
			`not starting "opencode · work": its command sets a model, or where the model is served from, in a way partyline did not choose or cannot read (--agent), and ` + only + show},
		{"a settings file in the session's folder that sets a model", Spec{Label: "claude · work", Argv: []string{"claude", "--settings", "s.json"}, Dir: dir},
			`not starting "claude · work": its command sets a model, or where the model is served from, in a way partyline did not choose or cannot read (--settings with a model), and ` + only + show},
		{"an engine whose model partyline cannot set", Spec{Label: "goose · work", Argv: []string{"goose", "session"}, Dir: dir},
			`not starting "goose · work": partyline has no confirmed way to set the model of goose, and ` + only + show},
		{"a program that is not an engine", Spec{Label: "wrapper", Argv: []string{"/opt/tools/run-agent"}, Dir: dir},
			`not starting "wrapper": "run-agent" is not an engine partyline knows, and the boundary ` + dir + ` allows only the engines opencode, claude, goose` + show},
		{"a loop", Spec{Run: "loop", Label: "the loop's builder (claude)", Dir: dir},
			`not starting the loop's builder (claude): loops are not available in a boundary yet, and ` + dir + ` is in the boundary ` + dir + show},
		{"a job", Spec{Run: "job", Label: "job nightly", Dir: filepath.Join(dir, "sub")},
			`not starting job nightly: jobs are not available in a boundary yet, and ` + filepath.Join(dir, "sub") + ` is in the boundary ` + dir + ". `ptln boundary check " + filepath.Join(dir, "sub") + "` shows the boundary"},
	} {
		if got := refusal(t, c.sp); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}

	// The same relative settings path from ptln's own folder, where the file sets no model, is
	// not what decides: only the session's folder does.
	if err := os.WriteFile(filepath.Join(dir, "s.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(here, "s.json"), []byte(`{"model":"other/large"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := Spec{Label: "claude · work", Argv: []string{"claude", "--settings", "s.json"}, Dir: dir}
	if err := boundaryAllowsLaunch(&sp); err != nil {
		t.Errorf("the settings file in ptln's own folder decided: %v", err)
	}

	// No model and no default model.
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"codex"}, Models: []string{"acme/secure-*", "acme/tiny"}})
	want := `not starting "codex · work": it names no model and the boundary ` + dir + ` has no default model; name one with --model (it allows only the models acme/secure-*, acme/tiny)` + show
	if got := refusal(t, Spec{Label: "codex · work", Argv: []string{"codex"}, Dir: dir}); got != want {
		t.Errorf("no model and no default:\n got %s\nwant %s", got, want)
	}
	// No engine listed at all.
	declareBoundaries(t, boundary{Path: dir, Engines: []string{}, Models: []string{}})
	want = `not starting "opencode · work": the boundary ` + dir + ` allows no engine, and opencode is not one of them` + show
	if got := refusal(t, Spec{Label: "opencode · work", Argv: []string{"opencode"}, Dir: dir}); got != want {
		t.Errorf("no engine listed:\n got %s\nwant %s", got, want)
	}
}

// An allowed session starts on the boundary's default model when it names none, and on its own
// model when that is allowed. A session with no folder of its own is in ptln's folder.
func TestBoundaryStartsOnTheDefaultModel(t *testing.T) {
	dir := secureBoundary(t, "codex", "claude")
	sp := Spec{Label: "codex · work", Key: "new-codex-1", Argv: []string{"codex"}, Dir: filepath.Join(dir, "sub")}
	if err := boundaryAllowsLaunch(&sp); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sp.Argv, []string{"codex", "-m", "acme/secure-large"}) || sp.LaunchModel != "acme/secure-large" || sp.Key != "new-codex-1" {
		t.Fatalf("spec after the check: %+v", sp)
	}
	again := sp
	if err := boundaryAllowsLaunch(&again); err != nil || !reflect.DeepEqual(again, sp) {
		t.Fatalf("asking twice changed the spec: %+v, %v", again, err)
	}
	named := Spec{Argv: []string{"claude", "--resume", "abc", "--model", "acme/secure-small"}, Dir: dir}
	if err := boundaryAllowsLaunch(&named); err != nil || !reflect.DeepEqual(named.Argv, []string{"claude", "--resume", "abc", "--model", "acme/secure-small"}) {
		t.Fatalf("a session on an allowed model: %+v, %v", named, err)
	}
	t.Chdir(dir)
	inherits := Spec{Argv: []string{"codex"}}
	if err := boundaryAllowsLaunch(&inherits); err != nil || !reflect.DeepEqual(inherits.Argv, []string{"codex", "-m", "acme/secure-large"}) {
		t.Fatalf("a session with no folder of its own: %+v, %v", inherits, err)
	}
	outside := Spec{Argv: []string{"gemini"}, Dir: t.TempDir()}
	if err := boundaryAllowsLaunch(&outside); err != nil || !reflect.DeepEqual(outside.Argv, []string{"gemini"}) {
		t.Fatalf("a session outside the boundary: %+v, %v", outside, err)
	}
}

// With no boundaries file and no last-good list the check changes nothing, refuses nothing and
// writes nothing, for every kind of launch.
func TestBoundaryUnusedLeavesEveryLaunchAsItWas(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for _, sp := range []Spec{
		{Label: "claude · x", Key: "k1", Argv: []string{"claude", "--settings", `{"hooks":{}}`, "--dangerously-skip-permissions"}, Dir: dir},
		{Label: "codex · x", Argv: []string{"codex", "-c", `model="other/large"`, "--profile", "p"}, Dir: dir},
		{Label: "opencode · x", Argv: []string{"opencode", "-m", "other/large"}, Dir: dir, LaunchModel: "other/large"},
		{Label: "opencode · x", Argv: []string{"opencode"}},
		{Label: "goose · x", Argv: []string{"goose", "session"}, Dir: dir},
		{Label: "wrapper", Argv: []string{"/opt/tools/run-agent", "--model", "x"}, Dir: dir},
		{Run: "loop", Label: "the loop's builder (codex)", Dir: dir},
		{Run: "job", Label: "job nightly", Dir: dir},
		{Run: "background", Label: "a claude run", Argv: []string{"claude", "-p"}, Dir: dir},
	} {
		before := sp
		before.Argv = append([]string(nil), sp.Argv...)
		if err := boundaryAllowsLaunch(&sp); err != nil || !reflect.DeepEqual(sp, before) {
			t.Errorf("%+v: err %v, spec now %+v", before, err, sp)
		}
	}
	if entries, _ := os.ReadDir(stateDir()); len(entries) != 0 {
		t.Fatalf("asking wrote state: %v", entries)
	}
	// The commands the headless paths build are what they were.
	cmd, err := headlessClaude(t.Context(), dir, "hi", "Read", "--model", "small")
	if err != nil || !reflect.DeepEqual(cmd.Args, []string{"claude", "-p", "hi", "--restricted", "--strict-mcp-config", "--tools", "Read", "--model", "small"}) || cmd.Dir != dir || cmd.Env != nil {
		t.Fatalf("headlessClaude: %v %v %v", cmd, err, cmd.Env)
	}
}

// After the last boundary is removed, both files are there and empty, and everything launches.
func TestBoundaryRemovedLetsLaunchesProceed(t *testing.T) {
	dir := secureBoundary(t, "opencode")
	refusal(t, Spec{Argv: []string{"claude"}, Dir: dir})
	if _, err := runBoundary("", "rm", dir); err != "" {
		t.Fatal(err)
	}
	if mustRead(t, boundariesPath()) != "{\n  \"boundaries\": []\n}\n" || mustRead(t, boundariesListPath()) != "[]\n" {
		t.Fatal("the last rm did not leave an empty file and an empty list")
	}
	for _, sp := range []Spec{{Argv: []string{"claude"}, Dir: dir}, {Argv: []string{"opencode"}, Dir: dir}, {Run: "loop", Label: "a loop", Dir: dir}} {
		before := append([]string(nil), sp.Argv...)
		if err := boundaryAllowsLaunch(&sp); err != nil || !reflect.DeepEqual(sp.Argv, before) {
			t.Errorf("%v after the last rm: %v, argv %v", before, err, sp.Argv)
		}
	}
}

// A boundaries file that cannot be read refuses launches wherever membership cannot be answered:
// in the paths it last named when that list survives, and everywhere when it does not.
func TestBoundaryUnreadableFileRefusesLaunches(t *testing.T) {
	launch := func(dir string) error {
		return boundaryAllowsLaunch(&Spec{Label: "opencode · work", Argv: []string{"opencode", "-m", "acme/secure-large"}, Dir: dir})
	}
	t.Run("with a last-good list", func(t *testing.T) {
		dir, other := secureBoundary(t, "opencode"), t.TempDir()
		if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		want := `not starting "opencode · work": the boundaries file ` + boundariesPath() + ` cannot be read: line 1: the file is cut off (unexpected EOF), and ` + dir + ` was in the boundary ` + dir + " when it could last be read. Fix or restore the file; `ptln boundary ls` shows what is wrong with it"
		if err := launch(dir); err == nil || err.Error() != want {
			t.Errorf("in the listed path:\n got %v\nwant %s", err, want)
		}
		if err := launch(other); err != nil {
			t.Errorf("in an unrelated directory: %v", err)
		}
		if err := boundaryAllowsLaunch(&Spec{Run: "loop", Label: "a loop", Dir: dir}); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("a loop in the listed path: %v", err)
		}
	})
	t.Run("with no usable list", func(t *testing.T) {
		dir, other := secureBoundary(t, "opencode"), t.TempDir()
		_ = os.WriteFile(boundariesPath(), []byte("{"), 0o600)
		_ = os.Remove(boundariesListPath())
		for _, d := range []string{dir, other} {
			want := `not starting "opencode · work": the boundaries file ` + boundariesPath() + ` cannot be read: line 1: the file is cut off (unexpected EOF), and no list of the boundaries it declared survives, so whether ` + d + " is in a boundary is unknown. Fix or restore the file; `ptln boundary ls` shows what is wrong with it"
			if err := launch(d); err == nil || err.Error() != want {
				t.Errorf("in %s:\n got %v\nwant %s", d, err, want)
			}
			for _, sp := range []Spec{{Argv: []string{"claude"}, Dir: d}, {Argv: []string{"codex"}, Dir: d}, {Run: "job", Label: "job x", Dir: d}} {
				if err := boundaryAllowsLaunch(&sp); err == nil || !strings.Contains(err.Error(), "is unknown") {
					t.Errorf("%v in %s: %v", sp.Argv, d, err)
				}
			}
		}
	})
	t.Run("both files deleted", func(t *testing.T) {
		// A directory that is not a repository rests on the files alone: with both gone, nothing
		// is declared there. A repository carries its marker, and stays refused.
		dir, other := secureBoundary(t, "opencode"), t.TempDir()
		root, marker, _ := markedRepo(t)
		_ = os.Remove(boundariesPath())
		_ = os.Remove(boundariesListPath())
		for _, d := range []string{dir, other} {
			if err := launch(d); err != nil {
				t.Errorf("in %s: %v", d, err)
			}
		}
		want := `not starting "opencode · work": the repository ` + root + ` carries a boundary marker (` + marker + `), and no boundary in ` + boundariesPath() + " has its id, so what the boundary allows is unknown. Declare it again with `ptln boundary add " + root + "`, or remove the marker with `ptln boundary rm " + root + "`"
		if err := launch(root); err == nil || err.Error() != want {
			t.Errorf("in the repository:\n got %v\nwant %s", err, want)
		}
	})
	t.Run("missing with a list", func(t *testing.T) {
		dir, other := secureBoundary(t, "opencode"), t.TempDir()
		_ = os.Remove(boundariesPath())
		want := `not starting "opencode · work": the boundaries file ` + boundariesPath() + ` is missing, and boundaries were declared in it before, and ` + dir + ` was in the boundary ` + dir + " when it could last be read. Fix or restore the file; `ptln boundary ls` shows what is wrong with it"
		if err := launch(dir); err == nil || err.Error() != want {
			t.Errorf("in the listed path:\n got %v\nwant %s", err, want)
		}
		if err := launch(other); err != nil {
			t.Errorf("in an unrelated directory: %v", err)
		}
	})
}
