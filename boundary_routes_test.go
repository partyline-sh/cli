package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

// standInEngines puts programs named claude, codex and opencode first on PATH. Each one, if it
// ever ran, would leave a file; ran reports the ones that did. No engine is installed or started.
func standInEngines(t *testing.T) (ran func() []string) {
	t.Helper()
	bin, marks := t.TempDir(), t.TempDir()
	for _, name := range []string{"claude", "codex", "opencode"} {
		script := "#!/bin/sh\ntouch '" + filepath.Join(marks, name) + "'\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		entries, _ := os.ReadDir(marks)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
}

// boundaryRepo is a repository declared as a boundary that lists opencode only.
func boundaryRepo(t *testing.T) string {
	t.Helper()
	repo, _ := loopRepo(t)
	root, _, err := boundaryRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: root, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	return repo
}

// Every route a loop takes to an engine is refused in a boundary, before the engine, before a
// copy of the work is made, and before anything about a dispute is sent to the outside estimate.
func TestBoundaryRefusesEveryLoopRoute(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	repo := boundaryRepo(t)
	const rule = ": loops are not available in a boundary yet, and "
	in := func(dir string) string {
		return dir + " is in the boundary " + resolveDir(repo) + ". `ptln boundary check " + dir + "` shows the boundary"
	}
	claude, codex := loopEngine{Name: "claude", Model: "opus"}, loopEngine{Name: "codex"}

	_, _, err := runBuilder(t.Context(), codex, repo, "build it", filepath.Join(t.TempDir(), "last"), io.Discard)
	wantErr(t, "codex builder", err, "not starting the loop's builder (codex)"+rule+in(repo))
	_, _, err = runBuilder(t.Context(), claude, repo, "build it", "", io.Discard)
	wantErr(t, "claude builder", err, "not starting the loop's builder (claude:opus)"+rule+in(repo))

	// Reviewers read a snapshot, which has no git link to the repository.
	snap, err := takeSnapshot(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Cleanup()
	_, _, err = runReviewer(t.Context(), claude, snap.Dir, "review it")
	wantErr(t, "claude reviewer", err, "not starting the loop's reviewer (claude:opus)"+rule+in(snap.Dir))
	_, _, err = runReviewer(t.Context(), codex, snap.Dir, "review it")
	wantErr(t, "codex reviewer", err, "not starting the loop's reviewer (codex)"+rule+in(snap.Dir))

	err = startContractor(&contractor{Role: "builder", Engine: "codex", Dir: repo, Argv: []string{"true"}})
	wantErr(t, "contractor", err, "not starting the loop's builder"+rule+in(repo))
	if all := loadContractors(); len(all) != 0 {
		t.Errorf("a refused contractor was recorded: %+v", all)
	}

	r := testLoopRun(t, repo)
	scratchBefore, _ := os.ReadDir(scratchRecords())
	if got := arbitrate(r, "F1-1"); got.Err != "not starting the loop's arbiter"+rule+in(repo) {
		t.Errorf("arbiter: %q", got.Err)
	}
	_, err = reviewBriefs(r, map[string]string{"step-1.md": "a brief"}, "review", "batch-")
	wantErr(t, "batch review", err, "not starting the batch review"+rule+in(repo))
	if after, _ := os.ReadDir(scratchRecords()); len(after) != len(scratchBefore) {
		t.Error("a refused arbiter or batch review made a copy of the work")
	}

	// The decider asks before the outside estimate is sent the dispute.
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; w.WriteHeader(500) }))
	defer srv.Close()
	prev := jevEndpoint
	jevEndpoint = srv.URL
	defer func() { jevEndpoint = prev }()
	if err := saveJevKey("jev-key"); err != nil {
		t.Fatal(err)
	}
	ruling := decideRuling(r, loopTracked{ID: "F1-1", Dispute: "it is there already"})
	if ruling.Decision != "fix" || ruling.Reason != "no model may rule, so the finding stands: not starting the loop's decider"+rule+in(repo) {
		t.Errorf("decider: %+v", ruling)
	}
	if asked != 0 {
		t.Errorf("the outside estimate was asked %d time(s) about work in a boundary", asked)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
}

func wantErr(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Errorf("%s:\n got %v\nwant %s", what, err, want)
	}
}

// A job in a boundary is refused when it is started, before a run is prepared, and its command
// is refused as well.
func TestBoundaryRefusesJobs(t *testing.T) {
	f := newJobsRunnerFixture(t, "exit 0")
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	declareBoundaries(t, boundary{Path: f.repo, Engines: []string{"codex"}, Models: []string{"*"}})
	want := "not starting job " + f.d.ID() + ": jobs are not available in a boundary yet, and " + f.repo + " is in the boundary " + f.repo + ". `ptln boundary check " + f.repo + "` shows the boundary"
	_, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	wantErr(t, "start", err, want)
	if runs, _ := f.r.rawList(""); len(runs) != 0 {
		t.Errorf("a refused job left a run: %+v", runs)
	}
	d := f.d
	d.Job.Capabilities = []jobs.Capability{jobs.CapFull}
	_, err = jobsEngineCommand(d, t.TempDir(), t.TempDir(), f.repo)
	wantErr(t, "command", err, want)
	// The preflight, which has no checkout yet, still builds its command. Outside the boundary a
	// codex job is not started either while a boundary exists (TestCodexJobsAreRefusedWhileABoundaryExists).
	if cmd, err := jobsEngineCommand(d); err != nil || cmd.Args[0] != "codex" {
		t.Errorf("preflight command: %v, %v", cmd, err)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
}

// The runs nobody sits in (memory capture, the overview) follow the same rule as a session, and
// read a copy of the repository that is still inside its boundary.
func TestBoundaryCoversBackgroundClaudeRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	repo := boundaryRepo(t)
	root := resolveDir(repo)
	_, err := headlessClaude(t.Context(), repo, "hi", "", "--model", "small")
	wantErr(t, "claude where it is not listed", err, "not starting a claude run in "+repo+": the boundary "+root+" allows only the engine opencode, and claude is not one of them. `ptln boundary check "+repo+"` shows the boundary")
	if facts := captureDistil(repo, "a transcript"); facts != nil {
		t.Errorf("capture returned %v", facts)
	}
	// The overview is off in a boundary whatever it lists (boundary_off.go), so it never gets as
	// far as the launch rule.
	_, err = generateOverview(repo, "")
	wantErr(t, "overview", err, "not writing the overview: "+repo+" is in the boundary "+root+", and the memory overview is off inside a boundary. `ptln boundary check "+repo+"` shows the boundary")

	declareBoundaries(t, boundary{Path: root, Engines: []string{"claude"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	_, err = headlessClaude(t.Context(), repo, "hi", "", "--model", "small")
	wantErr(t, "a model that is not listed", err, "not starting a claude run in "+repo+": the boundary "+root+" allows only the model acme/secure-*, and small matches none of them. `ptln boundary check "+repo+"` shows the boundary")
	// The default model is put only on a session: a run nobody sits in must name its own.
	_, err = headlessClaude(t.Context(), repo, "hi", "Read", "--output-format", "json")
	wantErr(t, "a run that names no model", err, "not starting a claude run in "+repo+": it names no model, and partyline puts the default model of the boundary "+root+" only on a session. `ptln boundary check "+repo+"` shows the boundary")
	cmd, err := headlessClaude(t.Context(), repo, "hi", "Read", "--model", "acme/secure-small")
	if err != nil || !reflect.DeepEqual(cmd.Args, []string{"claude", "-p", "hi", "--restricted", "--strict-mcp-config", "--tools", "Read", "--model", "acme/secure-small"}) {
		t.Errorf("a run on an allowed model: %v, %v", cmd, err)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
}

// The routes a person takes to one session: the o key and _panel-engine.
func TestBoundaryRefusesSessionRoutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	repo := boundaryRepo(t)
	root := resolveDir(repo)
	t.Setenv("TMUX", "/tmp/none,1,0") // the o key would open a tmux window; it must not get that far
	_, err := openInNewTab(aiSession{Tool: "claude", ID: "0123456789abcdef", resumeArgv: []string{"claude", "--resume", "0123456789abcdef"}, resumeDir: repo})
	wantErr(t, "the o key", err, `not starting "claude session 01234567": the boundary `+root+" allows only the engine opencode, and claude is not one of them. `ptln boundary check "+repo+"` shows the boundary")

	t.Chdir(repo)
	here, _ := os.Getwd()
	err = panelEngine([]string{"codex", "resume", "abc"})
	wantErr(t, "_panel-engine", err, "not starting codex: the boundary "+root+" allows only the engine opencode, and codex is not one of them. `ptln boundary check "+here+"` shows the boundary")
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
}

// What partyline itself adds to a session's command (memory hooks, the chat folder, the status
// line, the ask tool) is not mistaken for a model set behind its back.
func TestBoundaryAllowsPartylinesOwnWiring(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	root, _, _ := boundaryRoot(repo)
	declareBoundaries(t, boundary{Path: root, Engines: []string{"claude", "codex"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	for _, bin := range []string{"claude", "codex"} {
		sp := prepareLaunchSpec(Spec{Label: bin, Argv: []string{bin}, Dir: repo})
		if err := boundaryAllowsLaunch(&sp); err != nil {
			t.Fatalf("%s as prepared (%q): %v", bin, sp.Argv, err)
		}
		if sp.LaunchModel != "acme/secure-large" {
			t.Fatalf("%s was not put on the default model: %q", bin, sp.Argv)
		}
		// What reaches the pane, and then _panel-engine's own check of it.
		argv := withClaudeQuota(sp, withCodexChatDir(bin, sp.Argv))
		pane := Spec{Argv: argv, Dir: repo}
		if err := boundaryAllowsLaunch(&pane); err != nil || !reflect.DeepEqual(pane.Argv, argv) {
			t.Fatalf("%s as it reaches the pane (%q): %v", bin, argv, err)
		}
	}
}

// Bare `ptln` and `ptln --resume` ask again for every saved session: one a boundary now refuses
// is not started, is named in the notice window, and stays in the saved set.
func TestBoundaryRechecksSavedSessionsOnStart(t *testing.T) {
	log := fixtureFake(t)
	t.Setenv("FIXTURE_EMPTY", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved := Spec{Label: "claude · work", Key: "ses_saved", Argv: []string{"claude", "--resume", "ses_saved"}, Dir: dir}
	b, _ := json.Marshal([]Spec{saved})
	if err := os.WriteFile(workspacePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	if err := tmuxBarePrepare(); err != nil {
		t.Fatalf("a refused session stopped ptln from starting: %v", err)
	}
	cmds, _ := os.ReadFile(log)
	if strings.Contains(string(cmds), "claude") {
		t.Fatalf("the refused session was started:\n%s", cmds)
	}
	pages, _ := filepath.Glob(filepath.Join(noticesDir(), "showing-*"))
	if len(pages) != 1 {
		t.Fatalf("notice pages: %v", pages)
	}
	page, _ := os.ReadFile(pages[0])
	want := `not starting "claude · work": the boundary ` + dir + " allows only the engine opencode, and claude is not one of them. `ptln boundary check " + dir + "` shows the boundary. It stays in the saved set until the boundary allows it, or you remove it from " + workspacePath() + "."
	if !strings.Contains(string(page), want) {
		t.Errorf("the notice does not say %q:\n%s", want, page)
	}
	saveWorkspace(nil)
	if kept := readWorkspaceFile(); len(kept) != 1 || !reflect.DeepEqual(kept[0], saved) {
		t.Fatalf("saved set after a save: %+v", kept)
	}
	// Once the boundary lists it, it is no longer held back.
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"claude"}, Models: []string{"*"}, DefaultModel: "acme/secure-large"})
	if kept := refusedWorkspaceSpecs(nil); len(kept) != 0 {
		t.Fatalf("still held back: %+v", kept)
	}
}
