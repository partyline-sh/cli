package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

// blockFixture is a repository declared as a boundary, and a folder outside it, on the system
// the read block was measured on. The boundary lies BELOW parent.
func blockFixture(t *testing.T) (repo, parent, outside string) {
	t.Helper()
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	parent = realDir(t, t.TempDir(), "work")
	repo = realDir(t, parent, "secure")
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "commit", "-q", "--allow-empty", "-m", "init")
	declareBoundaries(t, open(repo))
	return repo, parent, realDir(t, t.TempDir(), "elsewhere")
}

// indexKept is the session search index's folder as the rules name it: it is kept from every
// session that is kept from anything (boundary_protect.go), last in the list.
func indexKept() string { return resolveDir(searchDir()) }

// mcpKept is the folder of the files that hold boundary sessions' MCP servers, kept right after
// the index (boundary_mcp_files.go).
func mcpKept() string { return resolveDir(mcpConfigDir()) }

// What is kept from a session outside: the repository, its worktrees, a separate git directory,
// and partyline's own copies that exist at launch. A path inside another is left out.
func TestProtectedPathsFollowTheBoundarysCopies(t *testing.T) {
	repo, parent, _ := blockFixture(t)
	if got, err := protectedPaths(); err != nil || !slices.Equal(got, []string{repo, indexKept(), mcpKept()}) {
		t.Fatalf("the repository alone: %q %v", got, err)
	}
	tree := filepath.Join(parent, "secure-fix")
	gitIn(t, repo, "worktree", "add", "-q", tree)
	gitIn(t, repo, "worktree", "add", "-q", filepath.Join(repo, "nested"))
	copyDir := realDir(t, t.TempDir(), "ptln-copy")
	gone := filepath.Join(parent, "removed-copy")
	if err := saveScratch("ptest", scratchRecord{Path: copyDir, Source: repo}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveScratch("pgone", scratchRecord{Path: gone, Source: tree}); err != nil || os.Remove(gone) != nil {
		t.Fatal(err)
	}
	if got, err := protectedPaths(); err != nil || !slices.Equal(got, []string{repo, tree, copyDir, indexKept(), mcpKept()}) {
		t.Fatalf("with a worktree and a copy: %q %v", got, err)
	}
	if got, err := protectedPaths(repo); err != nil || len(got) != 0 {
		t.Fatalf("a session inside it is kept from: %q %v", got, err)
	}

	// A repository whose git directory is somewhere else: its objects hold every committed file.
	apart := realDir(t, parent, "apart")
	gitDir := filepath.Join(realDir(t, t.TempDir(), "gitdirs"), "apart.git")
	gitIn(t, apart, "init", "-q", "--separate-git-dir", gitDir)
	declareBoundaries(t, open(apart))
	got, err := protectedPaths()
	if err != nil || !slices.Equal(got, []string{apart, gitDir, indexKept(), mcpKept()}) {
		t.Fatalf("a separate git directory: %q %v", got, err)
	}
	settings, err := claudeBlockSettings("darwin", "", got)
	if err != nil || !strings.Contains(settings, `"Read(/`+gitDir+`/**)"`) || !strings.Contains(settings, `"denyRead":["`+apart+`","`+gitDir+`","`+indexKept()+`","`+mcpKept()+`"]`) {
		t.Fatalf("the rules leave the git directory out: %s %v", settings, err)
	}
}

// A boundaries file that was valid and is then corrupted: the rules still name the last good
// paths. With the last good list gone too, claude is not started.
func TestReadBlockSurvivesACorruptedBoundariesFile(t *testing.T) {
	repo, _, outside := blockFixture(t)
	loadBoundaries() // a reader puts the path on the last good list
	if err := os.WriteFile(boundariesPath(), []byte(`{"boundaries": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := Spec{Label: "claude · notes", Argv: []string{"claude"}, Dir: outside}
	got, _, err := withReadBlock(sp, sp.Argv)
	if err != nil || len(got) < 3 || !strings.Contains(got[2], `"Read(/`+repo+`/**)","Edit(/`+repo+`/**)"`) || !strings.Contains(got[2], `"denyRead":["`+repo+`","`+indexKept()+`","`+mcpKept()+`"]`) {
		t.Fatalf("with the file corrupted: %q %v", got, err)
	}
	if err := os.Remove(boundariesListPath()); err != nil {
		t.Fatal(err)
	}
	_, _, err = withReadBlock(sp, sp.Argv)
	if err == nil || !strings.HasPrefix(err.Error(), `not starting "claude · notes": the boundaries file `+boundariesPath()+" cannot be read") || !strings.Contains(err.Error(), boundaryFixFile) {
		t.Fatalf("with no last good list: %v", err)
	}
}

// A restricted claude run ignores settings, so with a tool it does not start in a folder that
// has a boundary below it. Every caller there is today still starts: they have no tools, or
// work in a temporary copy.
func TestHeadlessClaudeAboveABoundaryIsRefused(t *testing.T) {
	repo, parent, outside := blockFixture(t)
	_, err := headlessClaude(t.Context(), parent, "hi", "Read,Glob,Grep", "--model", "small")
	want := "not starting a claude run in " + parent + ": its file tools (Read,Glob,Grep) are confined to " + parent + ", and " + repo + ", which is in a data boundary, lies below that folder. " + readBlockShow
	if err == nil || err.Error() != want {
		t.Fatalf("above a boundary:\n got %v\nwant %s", err, want)
	}
	// Memory capture: no tools, in the session's own folder, wherever that is.
	if cmd, err := headlessClaude(t.Context(), parent, "hi", "", "--model", "small"); err != nil || cmd == nil {
		t.Errorf("no tools, above a boundary: %v", err)
	}
	// A reviewer and the overview: tools, in a temporary copy that has no boundary below it.
	cmd, err := headlessClaude(t.Context(), outside, "hi", "Read,Glob,Grep", "--model", "small")
	if err != nil || !slices.Equal(cmd.Args, []string{"claude", "-p", "hi", "--restricted", "--strict-mcp-config", "--tools", "Read,Glob,Grep", "--model", "small"}) {
		t.Errorf("beside a boundary: %v %v", cmd, err)
	}
	readBlockOS = "linux"
	if _, err := headlessClaude(t.Context(), outside, "hi", "Read", "--model", "small"); err == nil || !strings.Contains(err.Error(), "measured on macOS only") {
		t.Errorf("on linux, with a tool: %v", err)
	}

	// The callers, from the source: who they are, and the tools each asks for.
	callers := map[string]string{}
	fset := token.NewFileSet()
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "headlessClaude" {
					tools := "not a literal"
					if lit, ok := call.Args[3].(*ast.BasicLit); ok {
						tools, _ = strconv.Unquote(lit.Value)
					}
					callers[name+":"+fn.Name.Name] = tools
				}
				return true
			})
		}
	}
	wantCallers := map[string]string{
		"memory_capture.go:captureDistil":     "",               // no tools: it can read nothing
		"memory_overview.go:generateOverview": "Read,Glob,Grep", // in an export of the tree, made for it
		"loop_engine.go:runClaudeReviewer":    "Read,Glob,Grep", // in a snapshot of the work, made for it
	}
	if len(callers) != len(wantCallers) {
		t.Errorf("headlessClaude's callers changed: %v. Each one with a tool must work in a folder with no boundary below it", callers)
	}
	for who, tools := range wantCallers {
		if got, ok := callers[who]; !ok || got != tools {
			t.Errorf("%s calls headlessClaude with tools %q (found %v), want %q", who, got, ok, tools)
		}
	}
}

// The loop builder and a full claude job gain the rules and keep what they had. Stand-ins take
// the place of the engines; none is started here.
func TestBuilderAndJobCarryTheReadBlock(t *testing.T) {
	repo, _, outside := blockFixture(t)
	bin, args := t.TempDir(), filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + args + "'\necho '{\"type\":\"result\",\"result\":\"done\"}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	e := loopEngine{Name: "claude", Model: "small"}
	if _, _, err := runBuilder(context.Background(), e, outside, "build", "", new(strings.Builder)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(args)
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	blocked, _ := claudeBlockSettings("darwin", builderSettings, []string{repo, indexKept(), mcpKept()})
	want := slices.Clone(builderClaudeCmd(context.Background(), e, outside).Args[1:])
	want[slices.Index(want, "--settings")+1] = blocked
	if !slices.Equal(got, want) {
		t.Errorf("the builder:\n got %q\nwant %q", got, want)
	}

	d := jobs.Definition{Job: jobsTestJob("nightly")}
	d.Job.Engine, d.Job.Capabilities = "claude", []jobs.Capability{jobs.CapFull}
	cmd, err := jobsEngineCommand(d, "/results", "/worktree", outside)
	block, _ := claudeBlockSettings("darwin", "", []string{repo, indexKept(), mcpKept()})
	wantJob := []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions", "--add-dir", "/results", "--settings", block}
	if err != nil || !slices.Equal(cmd.Args, wantJob) {
		t.Errorf("a full claude job:\n got %q %v\nwant %q", cmd.Args, err, wantJob)
	}
	// The preflight has no checkout and builds what it always built.
	if cmd, err := jobsEngineCommand(d); err != nil || slices.Contains(cmd.Args, "--settings") {
		t.Errorf("preflight: %v %v", cmd, err)
	}
}

// With no boundary declared the builder's and the job's commands are what they were.
func TestNoBoundaryLeavesBuilderAndJobAlone(t *testing.T) {
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	d := jobs.Definition{Job: jobsTestJob("nightly")}
	d.Job.Engine, d.Job.Capabilities = "claude", []jobs.Capability{jobs.CapFull}
	cmd, err := jobsEngineCommand(d, "/results", "/worktree", dir)
	want := []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions", "--add-dir", "/results"}
	if err != nil || !slices.Equal(cmd.Args, want) {
		t.Errorf("a claude job: %q %v", cmd.Args, err)
	}
	args := builderClaudeCmd(context.Background(), loopEngine{Name: "claude"}, dir).Args
	if got, cover, err := withReadBlock(Spec{Run: "loop", Dir: dir}, args); err != nil || cover != "" || !slices.Equal(got, []string{"claude", "-p", "--permission-mode", "bypassPermissions", "--settings", builderSettings, "--output-format", "stream-json", "--verbose", "--no-session-persistence"}) {
		t.Errorf("the builder: %q %v", got, err)
	}
	if cmd, err := headlessClaude(t.Context(), dir, "hi", "Read"); err != nil || !slices.Equal(cmd.Args, []string{"claude", "-p", "hi", "--restricted", "--strict-mcp-config", "--tools", "Read"}) {
		t.Errorf("a restricted run: %v %v", cmd, err)
	}
}

// An engine with no read block is started as it was, and says so once per session.
func TestEngineWithNoReadBlockWarnsOncePerSession(t *testing.T) {
	_, _, outside := blockFixture(t)
	sp := Spec{Label: "gemini · notes", Key: "ses_g1", Argv: []string{"gemini"}, Dir: outside}
	for i := 0; i < 2; i++ {
		if got, cover, err := withReadBlock(sp, sp.Argv); err != nil || cover != "" || !slices.Equal(got, sp.Argv) {
			t.Fatalf("gemini: %q %q %v", got, cover, err)
		}
	}
	notices := pendingNotices()
	if len(notices) != 1 {
		t.Fatalf("%d notices, want one", len(notices))
	}
	b, _ := os.ReadFile(notices[0])
	if want := "gemini can read the files of your data boundaries: this engine has no read block Partyline can set. `ptln boundary check` lists what is and is not blocked\n"; string(b) != want {
		t.Errorf("the warning: %q", b)
	}
}
