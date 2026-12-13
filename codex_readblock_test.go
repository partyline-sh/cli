package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

// The measured profiles (section 3 of the measurements), around the deny entries.
func profileR(deny string) []string {
	return []string{"-c", `permissions.partyline_boundary_ro.filesystem={":root"="read",` + deny + `}`, "-c", `default_permissions="partyline_boundary_ro"`}
}

func profileB(deny, write string) []string {
	return []string{"-c", `permissions.partyline_boundary_rw.filesystem={":root"="read",` + deny + `,":workspace_roots"={"."="write"},` + write + `}`,
		"-c", `permissions.partyline_boundary_rw.network={enabled=true}`, "-c", `default_permissions="partyline_boundary_rw"`}
}

const tempAndSlashTmp = `":tmpdir"="write",":slash_tmp"="write"`

// noSandboxFlag: args carry nothing that sets a sandbox mode or turns the sandbox off.
func noSandboxFlag(t *testing.T, what string, args []string) {
	t.Helper()
	for _, bad := range []string{"-s", "--sandbox", "--full-auto", "--dangerously-bypass-approvals-and-sandbox", "--add-dir"} {
		if slices.Contains(args, bad) {
			t.Errorf("%s has %s: %q", what, bad, args)
		}
	}
	if joined := strings.Join(args, " "); strings.Contains(joined, "sandbox_workspace_write") || strings.Contains(joined, "sandbox_mode") {
		t.Errorf("%s sets the sandbox in config: %q", what, args)
	}
}

// The acceptance test. A codex session started outside a boundary carries one measured profile,
// placed last, that denies EVERY other boundary: a path with a space, the resolved path of one
// declared through a symlink, its worktree, and a separate git directory. Inside A it carries
// B's and not A's. With no boundary declared each role's command is what it was.
func TestCodexLaunchDeniesEveryOtherBoundary(t *testing.T) {
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	a := realDir(t, base, "alpha")
	b := realDir(t, base, "beta work")
	gitDir := filepath.Join(realDir(t, base, "gitdirs"), "beta.git")
	tree := filepath.Join(realDir(t, base, "trees"), "beta-fix")
	gitIn(t, a, "init", "-q")
	gitIn(t, b, "init", "-q", "--separate-git-dir", gitDir)
	for _, repo := range []string{a, b} {
		gitIn(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "commit", "-q", "--allow-empty", "-m", "init")
	}
	gitIn(t, b, "worktree", "add", "-q", tree)
	link := filepath.Join(realDir(t, base, "links"), "beta")
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	outside := realDir(t, base, "elsewhere")
	e := loopEngine{Name: "codex", Model: "acme/secure-large"}
	reviewer := Spec{Run: "loop", Label: "the loop's reviewer (codex)", Dir: outside}
	builder := Spec{Run: "loop", Label: "the loop's builder (codex)", Dir: outside}

	// No boundary: every role's command is the one it was given, the same words.
	typed := []string{"codex", "-s", "read-only", "--add-dir", "/somewhere"}
	if got, cover, err := withReadBlock(Spec{Label: "codex · notes", Argv: typed, Dir: outside}, typed); err != nil || cover != "" || &got[0] != &typed[0] || len(got) != len(typed) {
		t.Fatalf("no boundary, a session: %q %v", got, err)
	}
	review, build := codexReviewArgs(e, outside, "/l"), codexBuildArgs(e, outside, "/l", true)
	if got, err := codexReviewBlock(reviewer, review); err != nil || !slices.Equal(got, review) || !slices.Contains(got, "-s") {
		t.Fatalf("no boundary, a reviewer: %q %v", got, err)
	}
	if got, err := codexBuildBlock(builder, build, "/scratch"); err != nil || !slices.Equal(got, build) || !slices.Contains(got, "-s") {
		t.Fatalf("no boundary, a builder: %q %v", got, err)
	}

	declareBoundaries(t, open(a), open(link)) // B declared through the symlink
	denyB := `"` + b + `"="deny","` + tree + `"="deny","` + gitDir + `"="deny","` + indexKept() + `"="deny","` + mcpKept() + `"="deny"`
	denyAll := `"` + a + `"="deny",` + denyB

	// An interactive session: what was typed, then profile B, last.
	argv := []string{"codex", "resume", "0199-thread", "-m", "acme/secure-large", "-c", "model_reasoning_effort=high", "--add-dir", chatDir()}
	got, cover, err := withReadBlock(Spec{Label: "codex · notes", Argv: argv, Dir: outside}, argv)
	want := append([]string{"codex", "resume", "0199-thread", "-m", "acme/secure-large", "-c", "model_reasoning_effort=high"}, profileB(denyAll, tempAndSlashTmp)...)
	if _, tagged := decodeCover(cover); err != nil || !tagged || !slices.Equal(got, want) {
		t.Fatalf("outside every boundary:\n got %q %v\nwant %q", got, err, want)
	}
	noSandboxFlag(t, "an interactive session", got)
	inside := []string{"codex", "-m", "acme/secure-large"}
	got, _, err = withReadBlock(Spec{Label: "codex · alpha", Argv: inside, Dir: a}, inside)
	if want := append(slices.Clone(inside), profileB(denyB, tempAndSlashTmp)...); err != nil || !slices.Equal(got, want) {
		t.Fatalf("inside A:\n got %q %v\nwant %q", got, err, want)
	}

	// The reviewer and the arbiter: the read-only profile where -s read-only was.
	got, err = codexReviewBlock(reviewer, review)
	want = append([]string{"exec", "-", "--json", "-C", outside, "-o", "/l", "--skip-git-repo-check", "--ephemeral", "--ignore-user-config", "--ignore-rules",
		"-c", "project_doc_max_bytes=0", "-m", "acme/secure-large"}, profileR(denyAll)...)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("a reviewer:\n got %q %v\nwant %q", got, err, want)
	}
	noSandboxFlag(t, "a reviewer", got)

	// The builder, with the loop's own scratch folder: B2. Shared /tmp stays closed: no /tmp
	// entry, no :slash_tmp, no --add-dir.
	scratch := realDir(t, base, "scratch")
	temp, _ := filepath.EvalSymlinks(os.TempDir())
	head := []string{"exec", "-", "--json", "-C", outside, "-o", "/l", "--skip-git-repo-check", "--ephemeral", "-m", "acme/secure-large"}
	got, err = codexBuildBlock(builder, build, scratch)
	want = append(slices.Clone(head), profileB(denyAll, `"`+scratch+`"="write","`+temp+`"="write"`)...)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("a builder with a scratch folder:\n got %q %v\nwant %q", got, err, want)
	}
	noSandboxFlag(t, "a builder with a scratch folder", got)
	// (The exact argv above is the whole list of writable folders. Where the tests run on Linux
	// the user's own temp folder IS /tmp; codex is not started there while a boundary exists.)
	if joined := strings.Join(got, " "); strings.Contains(joined, "slash_tmp") || temp != "/tmp" && strings.Contains(joined, `"/tmp"`) || strings.Contains(joined, `"/private/tmp"`) {
		t.Errorf("a builder with its own folder can still write in /tmp: %s", joined)
	}
	// And with none: B, which also writes /tmp.
	got, err = codexBuildBlock(builder, codexBuildArgs(e, outside, "/l", false), "")
	if want := append(slices.Clone(head), profileB(denyAll, tempAndSlashTmp)...); err != nil || !slices.Equal(got, want) {
		t.Fatalf("a builder with no scratch folder:\n got %q %v\nwant %q", got, err, want)
	}
	noSandboxFlag(t, "a builder with no scratch folder", got)

	// A profile that cannot be made for the folders at hand refuses the builder.
	_, err = codexBuildBlock(builder, build, filepath.Join(a, "scratch-in-a-boundary"))
	if err == nil || !strings.HasPrefix(err.Error(), "not starting the loop's builder (codex): the folder "+filepath.Join(a, "scratch-in-a-boundary")+", which the builder writes in, cannot be resolved") {
		t.Errorf("a scratch folder that is not there: %v", err)
	}
	inA := realDir(t, a, "scratch")
	_, err = codexBuildBlock(builder, build, inA)
	wantErr(t, "a scratch folder inside a boundary", err, "not starting the loop's builder (codex): the folder "+inA+", which the builder writes in, lies in a boundary or cannot be written into codex's permissions table as it is. "+readBlockShow)

	// On Linux, where none of this was measured, codex is not started outside a boundary.
	readBlockOS = "linux"
	_, _, err = withReadBlock(Spec{Label: "codex · notes", Dir: outside}, []string{"codex"})
	wantErr(t, "linux", err, `not starting "codex · notes": the permission profile that keeps a boundary's files from codex was measured on macOS only, so on linux codex is not started outside a boundary while one exists. `+readBlockShow)
}

// What the person typed: anything that would switch the profile off or replace it refuses the
// launch, in both spellings and both forms; the rest is kept, with partyline's profile last.
func TestCodexRefusesWhatWouldDefeatTheProfile(t *testing.T) {
	repo, _, outside := blockFixture(t)
	profile := profileB(`"`+repo+`"="deny","`+indexKept()+`"="deny","`+mcpKept()+`"="deny"`, tempAndSlashTmp)
	why := ", which would switch off or replace the permission profile that keeps a boundary's files from codex (measured: a sandbox mode given as a flag switches the profile's deny rule off). " + readBlockShow
	for _, c := range []struct {
		argv []string
		word string
	}{
		{[]string{"codex", "-s", "workspace-write"}, "-s"},
		{[]string{"codex", "-sread-only"}, "-s"},
		{[]string{"codex", "--sandbox", "read-only"}, "--sandbox"},
		{[]string{"codex", "--sandbox=danger-full-access"}, "--sandbox"},
		{[]string{"codex", "--full-auto"}, "--full-auto"},
		{[]string{"codex", "--dangerously-bypass-approvals-and-sandbox"}, "--dangerously-bypass-approvals-and-sandbox"},
		{[]string{"codex", "-p", "work"}, "-p"},
		{[]string{"codex", "-pwork"}, "-p"},
		{[]string{"codex", "--profile", "work"}, "--profile"},
		{[]string{"codex", "--profile=work"}, "--profile"},
		{[]string{"codex", "--add-dir", "/somewhere"}, "--add-dir"},
		{[]string{"codex", "-as"}, "-as, which may be a group of short flags that includes -s"},
		{[]string{"codex", "-c", `sandbox_mode="danger-full-access"`}, "config override sandbox_mode"},
		{[]string{"codex", "-csandbox_mode=read-only"}, "config override sandbox_mode"},
		{[]string{"codex", "--config", "sandbox_mode=read-only"}, "config override sandbox_mode"},
		{[]string{"codex", "--config=sandbox_mode=read-only"}, "config override sandbox_mode"},
		{[]string{"codex", "-c", `default_permissions="mine"`}, "config override default_permissions"},
		{[]string{"codex", "-cdefault_permissions=mine"}, "config override default_permissions"},
		{[]string{"codex", "--config", `default_permissions="mine"`}, "config override default_permissions"},
		{[]string{"codex", "--config=default_permissions=mine"}, "config override default_permissions"},
		{[]string{"codex", "-c", `permissions.partyline_boundary_rw.filesystem={":root"="read"}`}, "config override permissions.partyline_boundary_rw.filesystem"},
		{[]string{"codex", `-cpermissions.mine.network={enabled=true}`}, "config override permissions.mine.network"},
		{[]string{"codex", "--config", `permissions.mine.filesystem={":root"="write"}`}, "config override permissions.mine.filesystem"},
		{[]string{"codex", `--config=permissions.mine.filesystem={":root"="write"}`}, "config override permissions.mine.filesystem"},
	} {
		got, _, err := withReadBlock(Spec{Label: "codex · notes", Dir: outside}, c.argv)
		if want := `not starting "codex · notes": its command has ` + c.word + why; got != nil || err == nil || err.Error() != want {
			t.Errorf("%q:\n got %q %v\nwant %s", c.argv, got, err, want)
		}
	}
	for _, argv := range [][]string{
		{"codex"},
		{"codex", "-c", "model_reasoning_effort=high"},
		{"codex", "--config", `sandbox_workspace_write.network_access=true`},
		{"codex", "-m", "acme/secure-large"},
		{"codex", "resume", "0199-thread", "--model=acme/secure-large", "--search"},
	} {
		got, _, err := withReadBlock(Spec{Label: "codex · notes", Dir: outside}, argv)
		if want := append(slices.Clone(argv), profile...); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q:\n got %q %v\nwant %q", argv, got, err, want)
		}
	}
	// Last means before the word that ends the options, when there is one.
	got, _, err := withReadBlock(Spec{Dir: outside}, []string{"codex", "--", "a prompt"})
	if want := append(append([]string{"codex"}, profile...), "--", "a prompt"); err != nil || !slices.Equal(got, want) {
		t.Errorf("with --: %q %v", got, err)
	}
	if _, err := codexProfileB([]string{`/Users/sam/a"b`}); err == nil || !strings.Contains(err.Error(), "a form that was not measured") {
		t.Errorf("a path that would need escaping: %v", err)
	}
}

// Codex inside the job sandbox was not measured: while a boundary exists a codex job, isolated
// or full, is refused before anything runs, and again by the supervisor's own check. A claude
// job is not affected, and with no boundary a codex job's command is what it was.
func TestCodexJobsAreRefusedWhileABoundaryExists(t *testing.T) {
	f := newJobsRunnerFixture(t, "exit 0")
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	full := f.d
	full.Job.Capabilities = []jobs.Capability{jobs.CapFull}
	before, err := jobsEngineCommand(full, "/results", "/worktree", f.repo)
	if err != nil || !slices.Equal(before.Args, []string{"codex", "exec", "--json", "--color", "never", "--ignore-user-config", "--ignore-rules", "--strict-config", "-c", `approval_policy="never"`, "--sandbox", "danger-full-access", "-"}) {
		t.Fatalf("no boundary: %v %v", before, err)
	}

	elsewhere := realDir(t, t.TempDir(), "secure")
	declareBoundaries(t, open(elsewhere))
	want := "not starting job " + f.d.ID() + ": a codex job is not started while a data boundary exists: codex inside the job sandbox was not measured with the permission profile that keeps a boundary's files from it. `ptln boundary ls` lists the boundaries"
	_, err = f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	wantErr(t, "start", err, want)
	if runs, _ := f.r.rawList(""); len(runs) != 0 {
		t.Errorf("a refused job left a run: %+v", runs)
	}
	jobsTestSandboxAvailable(t)
	isolated := f.d
	isolated.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}
	for name, d := range map[string]jobs.Definition{"isolated": isolated, "full": full} {
		_, err = jobsEngineCommand(d, "/results", "/worktree", f.repo)
		wantErr(t, name, err, want)
	}
	wantErr(t, "the supervisor's check", codexJobRefused("codex", f.d.ID()), want)
	if cmd, err := jobsEngineCommand(full); err != nil || cmd.Args[0] != "codex" {
		t.Errorf("the preflight, which starts nothing: %v %v", cmd, err)
	}
	claude := full
	claude.Job.Engine = "claude"
	if cmd, err := jobsEngineCommand(claude, "/results", "/worktree", f.repo); err != nil || cmd.Args[0] != "claude" || codexJobRefused("claude", "x") != nil {
		t.Errorf("a claude job: %v %v", cmd, err)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
}

// The reviewer and the builder, run against a stand-in for codex: what reaches it is the role's
// profile and no sandbox flag; and a refused run starts no process.
func TestCodexReviewerAndBuilderRunUnderTheProfile(t *testing.T) {
	repo, _, outside := blockFixture(t)
	bin, args := t.TempDir(), filepath.Join(t.TempDir(), "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + args + "'\nwhile [ $# -gt 0 ]; do [ \"$1\" = -o ] && echo done > \"$2\"; shift; done\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	reached := func() []string {
		b, _ := os.ReadFile(args)
		_ = os.Remove(args)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
	e := loopEngine{Name: "codex"}
	deny := `"` + repo + `"="deny","` + indexKept() + `"="deny","` + mcpKept() + `"="deny"`

	if out, _, err := runCodexReviewer(context.Background(), e, outside, "review"); err != nil || strings.TrimSpace(out) != "done" {
		t.Fatalf("reviewer: %q %v", out, err)
	}
	got := reached()
	if n := len(got); n < 4 || !slices.Equal(got[n-4:], profileR(deny)) {
		t.Errorf("the reviewer was started with %q", got)
	}
	noSandboxFlag(t, "the reviewer", got)

	last := filepath.Join(t.TempDir(), "last")
	if out, _, err := runBuilder(context.Background(), e, outside, "build", last, new(strings.Builder)); err != nil || out != "done" {
		t.Fatalf("builder: %q %v", out, err)
	}
	got = reached()
	if n := len(got); n < 6 || !slices.Equal(got[n-6:], profileB(deny, tempAndSlashTmp)) {
		t.Errorf("the builder was started with %q", got)
	}
	noSandboxFlag(t, "the builder", got)

	readBlockOS = "linux"
	want := "the permission profile that keeps a boundary's files from codex was measured on macOS only, so on linux codex is not started outside a boundary while one exists. " + readBlockShow
	_, _, err := runCodexReviewer(context.Background(), e, outside, "review")
	wantErr(t, "a refused reviewer", err, "not starting the loop's reviewer (codex): "+want)
	_, _, err = runBuilder(context.Background(), e, outside, "build", last, new(strings.Builder))
	wantErr(t, "a refused builder", err, "not starting the loop's builder (codex): "+want)
	if _, err := os.Stat(args); err == nil {
		t.Error("a refused run started codex")
	}
}
