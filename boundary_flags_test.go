package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	eng "partyline.sh/partyline/internal/engine"
)

// An engine started outside the boundary and pointed into it by its own flags is asked about
// the directory it is pointed at.
func TestBoundaryAsksAboutDirectoriesTheEngineIsPointedAt(t *testing.T) {
	dir := secureBoundary(t, "opencode")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := resolveDir(t.TempDir())
	rel, _ := filepath.Rel(outside, dir)
	notListed := func(engine, asked string) string {
		return "the boundary " + dir + " allows only the engine opencode, and " + engine + " is not one of them. `ptln boundary check " + asked + "` shows the boundary"
	}
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"codex", "--cd", dir}, notListed("codex", dir)},
		{[]string{"codex", "-C", filepath.Join(dir, "sub")}, notListed("codex", filepath.Join(dir, "sub"))},
		{[]string{"codex", "-C" + dir}, notListed("codex", dir)},
		{[]string{"codex", "--cd=" + dir, "resume", "abc"}, notListed("codex", dir)},
		{[]string{"codex", "--cd", rel}, notListed("codex", dir)},
		{[]string{"codex", "--add-dir", dir}, notListed("codex", dir)},
		{[]string{"claude", "--add-dir", "/nowhere/else", dir}, notListed("claude", dir)},
		{[]string{"gemini", "--include-directories", "/nowhere/else," + dir}, notListed("gemini", dir)},
		{[]string{"agy", "--add-dir", dir}, notListed("antigravity", dir)},
		{[]string{"prime-agent", "--cwd", dir}, notListed("prime-agent", dir)},
		{[]string{"opencode", dir, "-m", "other/large"}, "the boundary " + dir + " allows only the model acme/secure-*, and other/large matches none of them. `ptln boundary check " + dir + "` shows the boundary"},
	} {
		sp := Spec{Label: "x", Argv: c.argv, Dir: outside}
		if err := boundaryAllowsLaunch(&sp); err == nil || err.Error() != `not starting "x": `+c.want {
			t.Errorf("%q:\n got %v\nwant %s", c.argv, err, c.want)
		}
	}
	// opencode given the boundary's directory, naming no model, is decided by the opencode.json
	// of the directory it is given, and nothing is added to its command.
	sp := Spec{Argv: []string{"opencode", rel}, Dir: outside}
	if err := boundaryAllowsLaunch(&sp); err == nil || !strings.Contains(err.Error(), "there is no "+filepath.Join(dir, "opencode.json")) {
		t.Errorf("opencode pointed into the boundary with no project file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(`{"model": "acme/secure-large"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := boundaryAllowsLaunch(&sp); err != nil || !reflect.DeepEqual(sp.Argv, []string{"opencode", rel}) {
		t.Errorf("opencode pointed into the boundary: %q, %v", sp.Argv, err)
	}
	// Pointed somewhere that is in no boundary, nothing changes.
	sp = Spec{Argv: []string{"codex", "--cd", t.TempDir()}, Dir: outside}
	if err := boundaryAllowsLaunch(&sp); err != nil || len(sp.Argv) != 3 {
		t.Errorf("codex pointed elsewhere: %q, %v", sp.Argv, err)
	}
}

// What can set the model, or where it is served from, behind partyline's back is refused in a
// boundary: short flags written together, a base URL or provider override, an environment
// assignment, another server.
func TestBoundaryRefusesAModelOrEndpointSetAnotherWay(t *testing.T) {
	dir := secureBoundary(t, "opencode", "claude", "codex")
	for _, c := range []struct {
		argv  []string
		doubt string
	}{
		{[]string{"opencode", "-cm", "other/large"}, "-cm may be a group of short flags that includes the model flag"},
		{[]string{"codex", "-cm", "other/large"}, "-cm may be a group of short flags that includes the model flag"},
		{[]string{"codex", "-c", `openai_base_url="https://models.example/v1"`}, "config override openai_base_url"},
		{[]string{"codex", "--config", `chatgpt_base_url="https://models.example"`}, "config override chatgpt_base_url"},
		{[]string{"codex", "-c", `model_providers.acme.base_url="https://models.example/v1"`}, "config override model_providers.acme.base_url"},
		{[]string{"codex", "-c", "model_provider=acme"}, "config override model_provider"},
		{[]string{"codex", "-c", `shell_environment_policy.set.OPENAI_BASE_URL="https://models.example"`}, "config override shell_environment_policy.set.OPENAI_BASE_URL"},
		{[]string{"codex", "--oss"}, "--oss"},
		{[]string{"claude", "--settings", `{"env":{"ANTHROPIC_BASE_URL":"https://models.example"}}`}, "--settings that sets ANTHROPIC_BASE_URL"},
		{[]string{"claude", "ANTHROPIC_BASE_URL=https://models.example"}, "ANTHROPIC_BASE_URL is set on the command line, which can choose the model or where it is served from"},
		{[]string{"opencode", "--server", "https://models.example"}, "--server"},
	} {
		want := `not starting "x": its command sets a model, or where the model is served from, in a way partyline did not choose or cannot read (` + c.doubt + `), and the boundary ` + dir + " allows only the model acme/secure-*. `ptln boundary check " + dir + "` shows the boundary"
		sp := Spec{Label: "x", Argv: c.argv, Dir: dir}
		if err := boundaryAllowsLaunch(&sp); err == nil || err.Error() != want {
			t.Errorf("%q:\n got %v\nwant %s", c.argv, err, want)
		}
	}
	// And `ptln boundary check` says what the check does not cover.
	out, errText := runBoundary("", "check", dir)
	if errText != "" || !strings.Contains(out, "Only the model's id is checked, not where it is served from: an engine's own configuration, a project settings file or the environment can point the same id at another endpoint.\nHooks and loop check commands are your own commands: partyline does not inspect what they start.\n") {
		t.Errorf("check: %q %q", out, errText)
	}
}

// The default model reaches a session's command by the path `ptln new --model` uses, for every
// engine that has one; an engine with none is refused.
func TestBoundaryDefaultModelUsesTheSessionModelPath(t *testing.T) {
	var engines []string
	for _, name := range eng.Names() {
		if spec, _ := eng.Lookup(name); len(spec.ModelFlags) > 0 {
			engines = append(engines, name)
		}
	}
	if !reflect.DeepEqual(engines, []string{"claude", "codex", "gemini", "opencode", "antigravity", "prime-agent"}) {
		t.Fatalf("the engines with a session model flag are %v: decide for each new one how a boundary puts it on its default model", engines)
	}
	dir := secureBoundary(t, eng.Names()...)
	for _, name := range eng.Names() {
		spec, _ := eng.Lookup(name)
		for _, argv := range [][]string{{spec.Bin}, {spec.Bin, "--resume", "abc"}} {
			sp := Spec{Label: name, Argv: argv, Dir: dir}
			err := boundaryAllowsLaunch(&sp)
			if name == "opencode" { // its interactive session is never given a model (boundary_opencode.go)
				if err == nil || !strings.Contains(err.Error(), "opencode starts on the model its project file names") || !reflect.DeepEqual(sp.Argv, argv) {
					t.Errorf("opencode %q in a boundary with no project file: %q, %v", argv, sp.Argv, err)
				}
				continue
			}
			want, werr := eng.WithSessionModelIn(dir, spec.Bin, argv, "acme/secure-large")
			if werr != nil { // no session model flag (goose, llm), or one partyline has no list for
				if err == nil {
					t.Errorf("%s has no way to be put on a model, and was started in a boundary", name)
				}
				continue
			}
			viaNew, _ := startOnModel(Spec{Label: name, Argv: argv, Dir: dir}, "acme/secure-large")
			if err != nil || !reflect.DeepEqual(sp.Argv, want) || !reflect.DeepEqual(sp.Argv, viaNew.Argv) || sp.LaunchModel != "acme/secure-large" {
				t.Errorf("%s %q: %q, %v; `ptln new --model` builds %q", name, argv, sp.Argv, err, want)
			}
		}
	}
}

// A shell is not an engine: it starts in a boundary. A shell given a command to run is not a
// plain shell, and a program that is no engine is refused when launched as a session.
func TestBoundaryLetsAPlainShellStart(t *testing.T) {
	dir := secureBoundary(t, "opencode")
	for _, argv := range [][]string{{"zsh"}, {"/bin/bash", "-l"}, {"-zsh"}, {"sh", "-i"}, {"fish", "--login"}} {
		sp := Spec{Label: "shell", Argv: argv, Dir: dir}
		if err := boundaryAllowsLaunch(&sp); err != nil || !reflect.DeepEqual(sp.Argv, argv) {
			t.Errorf("%q: %q, %v", argv, sp.Argv, err)
		}
	}
	for _, argv := range [][]string{{"sh", "-c", "claude"}, {"bash", "run.sh"}, {"env", "claude"}, {"sleep", "300"}} {
		if err := boundaryAllowsLaunch(&Spec{Label: "x", Argv: argv, Dir: dir}); err == nil || !strings.Contains(err.Error(), "is not an engine partyline knows") {
			t.Errorf("%q: %v", argv, err)
		}
	}
	if err := boundaryAllowsLaunch(&Spec{Run: "loop", Label: "a loop", Argv: []string{"zsh"}, Dir: dir}); err == nil {
		t.Error("a loop was started because its command was a shell")
	}
}

// A launch with no folder of its own, from a folder that no longer exists, cannot be placed:
// it is refused while a boundary is declared, and is as it was when none is.
func TestBoundaryLaunchFromAFolderThatIsGone(t *testing.T) {
	secureBoundary(t, "opencode")
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Getwd(); err == nil {
		// This system still answers for a folder that was removed; stand in for one that does not.
		real := launchCwd
		launchCwd = func() (string, error) { return "", os.ErrNotExist }
		defer func() { launchCwd = real }()
	}
	err := boundaryAllowsLaunch(&Spec{Label: "x", Argv: []string{"opencode", "-m", "acme/secure-large"}})
	if err == nil || !strings.HasPrefix(err.Error(), `not starting "x": the folder it would start in cannot be found (`) || !strings.HasSuffix(err.Error(), "), so whether it is in a boundary is unknown. `ptln boundary ls` lists the boundaries") {
		t.Fatalf("with a boundary declared: %v", err)
	}
	for _, p := range []string{boundariesPath(), boundariesListPath()} {
		_ = os.Remove(p)
	}
	if err := boundaryAllowsLaunch(&Spec{Label: "x", Argv: []string{"opencode"}}); err != nil {
		t.Fatalf("with nothing declared: %v", err)
	}
}

// Only a session a boundary refused when it was to be started is kept in the saved set. One the
// person closed is not, even while an unreadable boundaries file would refuse everything.
func TestBoundaryKeepsOnlyRefusedSessionsInTheSavedSet(t *testing.T) {
	dir := secureBoundary(t, "opencode")
	closed := Spec{Label: "closed", Key: "ses_closed", Argv: []string{"opencode", "-m", "acme/secure-large"}, Dir: t.TempDir()}
	refused := Spec{Label: "refused", Key: "ses_refused", Argv: []string{"claude"}, Dir: dir}
	b, _ := json.Marshal([]Spec{closed, refused})
	if err := os.WriteFile(workspacePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	good := mustRead(t, boundariesPath())
	_ = os.WriteFile(boundariesPath(), []byte("{"), 0o600)
	_ = os.Remove(boundariesListPath()) // unknown everywhere: every launch is refused
	if err := boundaryAllowsLaunch(&Spec{Argv: closed.Argv, Dir: closed.Dir}); err == nil {
		t.Fatal("the unknown state allowed a launch")
	}
	if kept := refusedWorkspaceSpecs(nil); len(kept) != 0 {
		t.Fatalf("closed sessions were kept: %+v", kept)
	}
	holdSession(refused.Key) // what tmuxMerge does when it refuses one
	if kept := refusedWorkspaceSpecs(nil); len(kept) != 1 || kept[0].Key != "ses_refused" {
		t.Fatalf("kept %+v, want only the refused session", kept)
	}
	_ = os.WriteFile(boundariesPath(), []byte(good), 0o600)
	if kept := refusedWorkspaceSpecs(nil); len(kept) != 1 || kept[0].Key != "ses_refused" {
		t.Fatalf("with the file fixed, kept %+v", kept)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"claude"}, Models: []string{"*"}, DefaultModel: "acme/secure-large"})
	if kept := refusedWorkspaceSpecs(nil); len(kept) != 0 || len(heldSessions()) != 0 {
		t.Fatalf("once allowed: kept %+v, held %v", kept, heldSessions())
	}
}

// With no boundary declared, the record a copy of a repository now carries changes nothing a
// sweep does: a folder whose process is alive, or whose loop is live, is not removed.
func TestBoundaryScratchRecordsAreSweptAsBefore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	gitT(t, repo, "commit", "-q", "--allow-empty", "-m", "head")
	dir, cleanup, err := exportHead(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	r := testLoopRun(t, repo)
	own, err := loopScratch(r)
	if err != nil {
		t.Fatal(err)
	}
	defer removeTree(own)
	sweepScratch(time.Now().Add(72 * time.Hour))
	for _, d := range []string{dir, own} {
		if _, err := os.Stat(d); err != nil {
			t.Fatalf("a sweep removed a folder still in use: %v", err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(stateDir())); len(entries) == 0 {
		t.Fatal("no state")
	}
	for _, name := range []string{"boundaries.json", "boundaries.last-good.json", "boundary-held.json"} {
		if _, err := os.Stat(filepath.Join(stateDir(), name)); err == nil {
			t.Fatalf("%s was written with no boundary declared", name)
		}
	}
}
