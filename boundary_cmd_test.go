package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runBoundary runs `ptln boundary <args>` with stdin as its input, and returns what it printed and
// the error it would exit on.
func runBoundary(stdin string, args ...string) (string, string) {
	var out strings.Builder
	err := boundaryCmd(args, strings.NewReader(stdin), &out)
	if err != nil {
		return out.String(), err.Error()
	}
	return out.String(), ""
}

func wantOutput(t *testing.T, what, got, gotErr, want, wantErr string) {
	t.Helper()
	if got != want || gotErr != wantErr {
		t.Fatalf("%s\n got output: %q\n     error: %q\nwant output: %q\n     error: %q", what, got, gotErr, want, wantErr)
	}
}

// Every command, start to finish, with the exact text.
func TestBoundaryCommandsRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	root, _ := filepath.EvalSymlinks(repo)
	sub := filepath.Join(root, "memory")
	described := root + "  (secure work)\n  engines        opencode\n  models         acme/secure-*\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n"

	out, err := runBoundary("", "ls")
	wantOutput(t, "ls with none", out, err, "no boundaries. Declare one with `ptln boundary add <dir> --engines <a,b> --models <pattern,...> --default-model <id>`\n", "")
	out, err = runBoundary("", "check", sub)
	wantOutput(t, "check with none", out, err, sub+" is not in a boundary.\n", "")
	if _, e := os.Stat(boundariesPath()); !os.IsNotExist(e) {
		t.Fatal("looking wrote a boundaries file")
	}

	out, err = runBoundary("", "add", sub, "--engines", "opencode", "--models=acme/secure-*", "--default-model", "acme/secure-large", "--label", "secure work")
	wantOutput(t, "add", out, err, "boundary added (repository, with its worktrees; marker "+filepath.Join(root, ".git", "partyline-boundary")+"):\n"+described, "")
	out, err = runBoundary("", "add", repo, "--engines", "claude")
	wantOutput(t, "add twice", out, err, "", root+" is already in the boundary "+root+". Change it with `ptln boundary edit "+root+"`")
	out, err = runBoundary("", "ls")
	wantOutput(t, "ls", out, err, described+"  status         ok\n", "")
	out, err = runBoundary("")
	wantOutput(t, "bare command lists", out, err, described+"  status         ok\n", "")
	out, err = runBoundary("", "check", sub)
	wantOutput(t, "check", out, err, sub+" is in the boundary "+root+": it is inside "+root+", which carries that boundary's marker ("+filepath.Join(root, ".git", "partyline-boundary")+").\n"+described+boundaryOffList+"Sessions running in it: none.\n"+boundaryLimits+mcpCheckText()+readBlockText(), "")

	out, err = runBoundary("", "edit", repo, "--models", "acme/secure-*, acme/tiny", "--label=")
	edited := root + "\n  engines        opencode\n  models         acme/secure-*, acme/tiny\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n"
	wantOutput(t, "edit", out, err, "boundary changed:\n"+edited, "")
	out, err = runBoundary("", "edit", repo, "--models", "other/*")
	wantOutput(t, "edit that contradicts", out, err, "", `boundary not changed: default_model "acme/secure-large" matches none of the boundary's model patterns (other/*)`)
	out, err = runBoundary("", "edit", repo)
	wantOutput(t, "edit with nothing", out, err, "", "ptln boundary edit: nothing to change\n"+boundaryUsage)
	out, err = runBoundary("", "edit", t.TempDir(), "--label", "x")
	if out != "" || !strings.HasSuffix(err, " is not in a boundary. `ptln boundary ls` lists them") {
		t.Fatalf("edit of a directory outside: %q %q", out, err)
	}
	out, err = runBoundary("", "add", t.TempDir(), "--engines", "nosuch")
	wantOutput(t, "add with a bad engine", out, err, "", `boundary not added: "nosuch" is not an engine partyline knows (known: claude, codex, gemini, opencode, goose, antigravity, llm, prime-agent)`)
	out, err = runBoundary("", "add", repo, "--override")
	wantOutput(t, "no override flag", out, err, "", "ptln boundary: unknown flag --override\n"+boundaryUsage)
	out, err = runBoundary("", "frobnicate")
	wantOutput(t, "unknown subcommand", out, err, "", "ptln boundary: unknown subcommand \"frobnicate\"\n"+boundaryUsage)
	out, err = runBoundary("", "ls")
	wantOutput(t, "ls after refusals", out, err, edited+"  status         ok\n", "")

	out, err = runBoundary("", "rm", sub)
	wantOutput(t, "rm", out, err, "boundary removed: "+root+" (0 left)\n", "")
	// Removing the last boundary leaves both files, empty; it deletes neither.
	if got := mustRead(t, boundariesPath()); got != "{\n  \"boundaries\": []\n}\n" {
		t.Fatalf("boundaries file after the last rm: %q", got)
	}
	if got := mustRead(t, boundariesListPath()); got != "[]\n" {
		t.Fatalf("last-good list after the last rm: %q", got)
	}
	for _, dir := range []string{repo, sub, "/"} {
		if b, e := boundaryFor(dir); b != nil || e != nil {
			t.Fatalf("after the last rm, boundaryFor(%s) = %+v, %v", dir, b, e)
		}
	}
	out, err = runBoundary("", "rm", repo)
	if out != "" || !strings.HasSuffix(err, " is not in a boundary. `ptln boundary ls` lists them") {
		t.Fatalf("rm of nothing: %q %q", out, err)
	}
}

// `add` with no flags asks for each field, and shows the models the engine itself lists.
func TestBoundaryAddAsks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	asked := []string{}
	real := boundaryModels
	boundaryModels = func(engine string) []string {
		asked = append(asked, engine)
		if engine == "opencode" {
			return []string{"acme/secure-large", "acme/secure-small", "other/open"}
		}
		return nil
	}
	defer func() { boundaryModels = real }()
	dir := t.TempDir()
	root, _ := filepath.EvalSymlinks(dir)
	const engines = "Engines that may start here, comma-separated (claude, codex, gemini, opencode, goose, antigravity, llm, prime-agent): "
	const patterns = "Model patterns allowed, comma-separated (the full id; * stands for any run of characters): "
	const def = "Default model, for a session started without --model (enter for none): "

	out, err := runBoundary("opencode, codex\nacme/secure-*\nacme/secure-large\n\n", "add", dir)
	wantOutput(t, "add that asks", out, err, "Declaring a boundary at "+root+".\n"+engines+
		"Models opencode lists:\n  acme/secure-large\n  acme/secure-small\n  other/open\n"+patterns+def+"Label (enter for none): "+
		"boundary added (directory):\n"+root+"\n  engines        opencode, codex\n  models         acme/secure-*\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n"+"This directory is not a git repository, so no marker is written into it: the boundary rests on "+boundariesPath()+" alone.\n", "")
	if strings.Join(asked, " ") != "opencode codex" {
		t.Fatalf("model lists asked of %v", asked)
	}

	other := t.TempDir()
	otherRoot, _ := filepath.EvalSymlinks(other)
	out, err = runBoundary("opencode\n", "add", other)
	wantOutput(t, "add cut short", out, err, "Declaring a boundary at "+otherRoot+".\n"+engines+
		"Models opencode lists:\n  acme/secure-large\n  acme/secure-small\n  other/open\n"+patterns, "boundary not added: the questions were not all answered")
	out, err = runBoundary("\n\n\n\n", "add", other)
	wantOutput(t, "add with every answer empty", out, err, "Declaring a boundary at "+otherRoot+".\n"+engines+patterns+def+"Label (enter for none): "+
		"boundary added (directory):\n"+otherRoot+"\n  engines        none: no engine may start here\n  models         none: no model is allowed here\n  default model  none: a session names its model with --model\n  mcp servers    none besides Partyline's own (partyline)\n"+"This directory is not a git repository, so no marker is written into it: the boundary rests on "+boundariesPath()+" alone.\n", "")
	// A second add of the same directory is refused before anything is asked.
	out, err = runBoundary("opencode\n", "add", dir)
	wantOutput(t, "add twice", out, err, "", root+" is already in the boundary "+root+". Change it with `ptln boundary edit "+root+"`")
}

// A file that cannot be used is said so, with where it is and how to restore or clear it; nothing
// overwrites it.
func TestBoundaryCommandsWithABrokenFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	one, two := t.TempDir(), t.TempDir()
	one, _ = filepath.EvalSymlinks(one)
	two, _ = filepath.EvalSymlinks(two)
	for _, dir := range []string{one, two} {
		if _, err := runBoundary("", "add", dir, "--engines", "opencode"); err != "" {
			t.Fatal(err)
		}
	}
	file, list := boundariesPath(), boundariesListPath()
	good := mustRead(t, file)

	_ = os.WriteFile(file, []byte(good[:40]), 0o600)
	broken := "the boundaries file " + file + " cannot be read: line 4: the file is cut off (unexpected EOF)"
	out, err := runBoundary("", "ls")
	wantOutput(t, "ls, unreadable", out, err, "", broken+".\nThese were boundaries when it could last be read, and stay refused until it is put right:\n  "+one+"\n  "+two+"\nFix the file at the line named, or restore it from a backup.")
	out, err = runBoundary("", "check", one)
	wantOutput(t, "check inside, unreadable", out, err, "", broken+", and "+one+" was in the boundary "+one+" when it could last be read. Fix or restore the file; `ptln boundary ls` shows what is wrong with it")
	out, err = runBoundary("", "check", "/")
	wantOutput(t, "check outside, unreadable", out, err, "", broken+". / was not in a boundary when it could last be read; `ptln boundary ls` shows what is wrong with it")
	for _, args := range [][]string{{"add", t.TempDir(), "--engines", "claude"}, {"edit", one, "--label", "x"}, {"rm", one}} {
		out, err = runBoundary("", args...)
		wantOutput(t, args[0]+", unreadable", out, err, "", broken+". Nothing was changed; `ptln boundary ls` says how to put it right")
	}
	if mustRead(t, file) != good[:40] {
		t.Fatal("a command overwrote the unreadable file")
	}

	_ = os.Remove(list)
	out, err = runBoundary("", "ls")
	wantOutput(t, "ls, unreadable and no list", out, err, "", broken+".\nNo list of the boundaries it declared survives, so every directory is treated as if it may be in a boundary.\nFix the file at the line named, or restore it from a backup; or, to declare that there are no boundaries, delete it.")
	out, err = runBoundary("", "check", "/")
	wantOutput(t, "check, unknown", out, err, "", broken+", and no list of the boundaries it declared survives, so whether / is in a boundary is unknown. Fix or restore the file; `ptln boundary ls` shows what is wrong with it")

	// Missing with a list: a recovery state, cleared one path at a time with rm.
	_ = os.WriteFile(file, []byte(good), 0o600)
	if _, err := runBoundary("", "ls"); err != "" {
		t.Fatal(err)
	}
	_ = os.Remove(file)
	missing := "the boundaries file " + file + " is missing, and boundaries were declared in it before"
	out, err = runBoundary("", "ls")
	wantOutput(t, "ls, missing", out, err, "", missing+".\nThese were boundaries when it could last be read, and stay refused until it is put right:\n  "+one+"\n  "+two+"\nRestore the file from a backup, or clear each path with `ptln boundary rm <path>`.")
	out, err = runBoundary("", "add", t.TempDir(), "--engines", "claude")
	wantOutput(t, "add, missing", out, err, "", missing+". Nothing was changed; `ptln boundary ls` says how to put it right")
	out, err = runBoundary("", "rm", one)
	wantOutput(t, "rm, missing", out, err, "boundary removed: "+one+" (1 left)\n", "")
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("clearing one of two earlier boundaries wrote the file")
	}
	if b, e := boundaryFor(one); b != nil || e != nil {
		t.Fatalf("the cleared path: %+v, %v", b, e)
	}
	if _, e := boundaryFor(two); e == nil {
		t.Fatal("the path still listed is no longer refused")
	}
	out, err = runBoundary("", "rm", two)
	wantOutput(t, "rm the last, missing", out, err, "boundary removed: "+two+" (0 left)\n", "")
	if mustRead(t, file) != "{\n  \"boundaries\": []\n}\n" || mustRead(t, list) != "[]\n" {
		t.Fatal("clearing the last earlier boundary did not leave an empty file and an empty list")
	}
	out, err = runBoundary("", "ls")
	wantOutput(t, "ls after clearing", out, err, "no boundaries. Declare one with `ptln boundary add <dir> --engines <a,b> --models <pattern,...> --default-model <id>`\n", "")
}
