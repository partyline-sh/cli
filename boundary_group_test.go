package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A file in the older form (one folder per entry, "path", "id" and "label" beside the rules) is
// read as boundaries of one folder each: the ids, the markers and the listing stay as they were,
// and the file keeps that form until a boundary has no folder or several.
func TestBoundaryOldFileIsReadAndWrittenBackAsBoundaries(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, marker, id := markedRepo(t)
	other := resolveDir(t.TempDir())
	old := `{
  "boundaries": [
    {"id": "` + id + `", "path": "` + root + `", "label": "secure work", "engines": ["opencode"], "models": ["acme/secure-*"], "default_model": "acme/secure-large"},
    {"path": "` + other + `", "engines": ["claude"], "models": ["*"]}
  ]
}
`
	if err := os.WriteFile(boundariesPath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	set := loadBoundaries()
	if set.broken != nil || len(set.groups) != 2 || set.groups[0].Name != "secure work" || len(set.groups[1].Folders) != 1 || set.groups[1].Name != "" {
		t.Fatalf("read as %+v (%v)", set.groups, set.broken)
	}
	if b, why, err := boundaryMatch(filepath.Join(root, "memory")); err != nil || b == nil || b.ID != id || b.Label != "secure work" || !strings.Contains(why, marker) {
		t.Fatalf("the marker no longer finds its boundary: %+v %q %v", b, why, err)
	}
	out, errText := runBoundary("", "ls")
	want := root + "  (secure work)\n  engines        opencode\n  models         acme/secure-*\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n  status         ok\n" +
		other + "\n  engines        claude\n  models         *\n  default model  none: a session names its model with --model\n  mcp servers    none besides Partyline's own (partyline)\n  status         ok\n" +
		// The first was declared with `add` (markedRepo), which says it there and then.
		mcpLegacyHead + " These allow none besides Partyline's own, and their sessions keep the servers they started with until restarted: " + other + ". Allow one with `ptln boundary edit <dir> --mcp-add <name>`.\n"
	wantOutput(t, "ls of an older file", out, errText, want, "")
	if mustRead(t, boundariesPath()) != old {
		t.Fatal("reading rewrote the file")
	}

	// A change that leaves every boundary with one folder keeps the older form, ids kept, so an
	// older ptln can still read the file.
	if _, errText := runBoundary("", "edit", other, "--name", "scratch"); errText != "" {
		t.Fatal(errText)
	}
	written := mustRead(t, boundariesPath())
	for _, s := range []string{`"label": "secure work"`, `"id": "` + id + `"`, `"label": "scratch"`} {
		if !strings.Contains(written, s) {
			t.Fatalf("written without %s:\n%s", s, written)
		}
	}
	if strings.Contains(written, `"folders"`) {
		t.Fatalf("written in the newer form while the older one holds it:\n%s", written)
	}
	// A boundary with no folder needs the newer form, and the command says an older ptln cannot
	// read it.
	out, errText = runBoundary("", "new", "empty", "--engines", "claude", "--models", "*")
	if errText != "" || !strings.Contains(out, "a ptln older than this one cannot read") {
		t.Fatalf("new: %q %q", out, errText)
	}
	written = mustRead(t, boundariesPath())
	for _, s := range []string{`"name": "secure work"`, `"id": "` + id + `"`, `"folders": [`, `"name": "empty"`} {
		if !strings.Contains(written, s) {
			t.Fatalf("written without %s:\n%s", s, written)
		}
	}
	if b, err := boundaryFor(root); err != nil || b == nil || b.ID != id {
		t.Fatalf("after the rewrite: %+v %v", b, err)
	}
	if got := mustRead(t, boundariesListPath()); !strings.Contains(got, root) || !strings.Contains(got, other) {
		t.Fatalf("last-good list: %s", got)
	}
}

// A file in the newer form that cannot be read is refused whole, with the line, and the folders
// the list holds stay refused, as with the older form.
func TestBoundaryUnreadableGroupFileFailsClosed(t *testing.T) {
	good := `{
  "boundaries": [
    {
      "name": "finance",
      "engines": ["opencode"],
      "models": ["acme/secure-*"],
      "folders": [
        {"path": "/work/one"},
        {"path": "/work/two"}
      ]
    },
    {
      "name": "empty",
      "engines": [],
      "models": [],
      "folders": []
    }
  ]
}
`
	for _, c := range []struct{ name, body, want string }{
		{"unknown folder field", strings.Replace(good, `{"path": "/work/two"}`, `{"path": "/work/two", "x": 1}`, 1), `line 9: unknown field "x"`},
		{"unknown boundary field", strings.Replace(good, `"name": "empty",`, `"name": "empty", "allow_all": true,`, 1), `line 13: unknown field "allow_all"`},
		{"relative folder", strings.Replace(good, `"/work/two"`, `"work/two"`, 1), `line 9: path "work/two" is not an absolute path`},
		{"folder twice", strings.Replace(good, `"/work/two"`, `"/work/one"`, 1), `line 9: path "/work/one" is declared twice`},
		{"no name and no folder", strings.Replace(good, `"name": "empty",`, ``, 1), `line 12: a boundary with no folders needs a name`},
		{"bad pattern", strings.Replace(good, `"acme/secure-*"`, `"acme/secure large"`, 1), `line 6: "acme/secure large" is not a model pattern: a pattern is a model id (ASCII letters, digits and . _ : / @ + = - [ ]) in which * stands for any run of characters`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			if err := os.WriteFile(boundariesPath(), []byte(good), 0o600); err != nil {
				t.Fatal(err)
			}
			if b, err := boundaryFor("/work/two/src"); err != nil || b == nil || b.Path != "/work/two" || b.Label != "finance" {
				t.Fatalf("the good file: %+v %v", b, err)
			}
			if _, err := parseBoundaryGroups([]byte(c.body)); err == nil || err.Error() != c.want {
				t.Fatalf("parse error:\n got %v\nwant %s", err, c.want)
			}
			_ = os.WriteFile(boundariesPath(), []byte(c.body), 0o600)
			if b, err := boundaryFor("/work/two/src"); b != nil || err == nil || !strings.Contains(err.Error(), "was in the boundary /work/two when it could last be read") {
				t.Fatalf("a folder of an unreadable file: %+v %v", b, err)
			}
			if _, errText := runBoundary("", "new", "other"); !strings.Contains(errText, "Nothing was changed") {
				t.Fatalf("a command changed an unreadable file: %q", errText)
			}
		})
	}
	t.Run("unreadable with no list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_ = os.WriteFile(boundariesPath(), []byte(strings.Replace(good, "]\n}", "", 1)), 0o600)
		if b, err := boundaryFor("/anywhere"); b != nil || err == nil || !strings.Contains(err.Error(), "is unknown") {
			t.Fatalf("no list: %+v %v", b, err)
		}
	})
}

// A boundary made with no folder covers nothing and refuses nothing until a folder joins it; the
// folder then carries its rules. Removing a folder leaves the boundary while it has another; the
// last one takes it away; rm --boundary takes every folder with it.
func TestBoundaryNamedCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	root := resolveDir(repo)
	plain := resolveDir(t.TempDir())

	out, errText := runBoundary("", "new", "finance", "--engines", "opencode", "--models", "acme/secure-*")
	wantOutput(t, "new", out, errText, "boundary added, with no folder yet:\nfinance\n  folders        none yet: add one with `ptln boundary add <dir> --to finance`\n  engines        opencode\n  models         acme/secure-*\n  default model  none: a session names its model with --model\n  mcp servers    none besides Partyline's own (partyline)\n"+
		"The boundaries file now holds a boundary with no folder or several, which a ptln older than this one cannot read: it would refuse every launch until upgraded.\n", "")
	if boundariesDeclared() {
		t.Fatal("a boundary with no folder counts as declared")
	}
	if _, errText = runBoundary("", "new", "FINANCE"); errText != `boundary not added: there is already a boundary named "finance"` {
		t.Fatalf("a second boundary of one name: %q", errText)
	}
	if _, errText = runBoundary("", "add", plain, "--to", "nosuch"); errText != `folder not added: no boundary is named "nosuch". `+"`ptln boundary ls` lists them" {
		t.Fatalf("add to a missing boundary: %q", errText)
	}
	if _, errText = runBoundary("", "add", plain, "--to", "finance", "--engines", "claude"); errText != boundaryUsage {
		t.Fatalf("rules beside --to: %q", errText)
	}
	if _, errText = runBoundary("", "add", plain, "--to", "finance"); errText != "" {
		t.Fatal(errText)
	}
	out, errText = runBoundary("", "add", repo, "--to", "finance")
	if errText != "" || !strings.HasPrefix(out, "folder added to the boundary finance (repository, with its worktrees; marker ") || !strings.Contains(out, "folders        "+plain+", "+root+"\n") {
		t.Fatalf("add --to: %q %q", out, errText)
	}
	b, err := boundaryFor(filepath.Join(root, "memory"))
	if err != nil || b == nil || b.Path != root || b.Label != "finance" || strings.Join(b.Engines, ",") != "opencode" {
		t.Fatalf("the joined folder: %+v %v", b, err)
	}
	if _, errText = runBoundary("", "edit", "--boundary", "finance", "--engines", "opencode,codex"); errText != "" {
		t.Fatal(errText)
	}
	if b, _ := boundaryFor(plain); b == nil || strings.Join(b.Engines, ",") != "opencode,codex" {
		t.Fatalf("an edit by name did not reach every folder: %+v", b)
	}

	out, errText = runBoundary("", "rm", plain)
	wantOutput(t, "rm one folder", out, errText, "folder removed from the boundary finance: "+plain+" (1 folder left in it)\n", "")
	if b, _ := boundaryFor(plain); b != nil {
		t.Fatalf("a removed folder is still inside: %+v", b)
	}
	out, errText = runBoundary("", "rm", "--boundary", "finance")
	wantOutput(t, "rm --boundary", out, errText, "boundary removed: finance ("+root+") (0 left)\n", "")
	if _, err := os.Stat(filepath.Join(root, ".git", boundaryMarkerName)); !os.IsNotExist(err) {
		t.Fatalf("the marker stayed: %v", err)
	}
	if got := mustRead(t, boundariesListPath()); got != "[]\n" {
		t.Fatalf("list after rm --boundary: %q", got)
	}
	for _, args := range [][]string{{"new"}, {"new", "a", "b"}, {"new", "x", "--to", "y"}, {"new", "x", "--name", "y"}, {"edit", plain, "--boundary", "x"}, {"rm", plain, "--boundary", "x"}, {"rm", "--boundary", "x", "--engines", "a"}, {"add", plain, "--boundary", "x"}} {
		if _, errText := runBoundary("", args...); errText != boundaryUsage {
			t.Errorf("%v: %q", args, errText)
		}
	}
	if _, errText = runBoundary("", "new", "bad\x01name"); !strings.Contains(errText, "is not a boundary name") {
		t.Fatalf("a name with a control character: %q", errText)
	}
}

// The folders of one boundary share its rules, not each other's files: a session in one is kept
// from the other, as from any other boundary.
func TestBoundaryFoldersAreKeptFromEachOther(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	one, two := resolveDir(t.TempDir()), resolveDir(t.TempDir())
	if err := withBoundaryLock(func() error {
		return saveBoundaryGroups([]boundaryGroup{{Name: "finance", Engines: []string{"claude"}, Models: []string{"*"}, Folders: []boundaryFolder{{Path: one}, {Path: two}}}})
	}); err != nil {
		t.Fatal(err)
	}
	paths, err := sessionProtectedPaths(Spec{Argv: []string{"claude"}, Dir: one})
	if err != nil || !slices.Contains(paths, two) || slices.Contains(paths, one) {
		t.Fatalf("kept from a session in %s: %v %v", one, paths, err)
	}
}
