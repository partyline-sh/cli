package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A folder's listing is its folders alone, read up to the cap: a folder with far more entries
// costs the cap, and the menu says it shows the first of them.
func TestDispatchListDirsIsCapped(t *testing.T) {
	was := dispatchDirCap
	dispatchDirCap = 100
	t.Cleanup(func() { dispatchDirCap = was })
	dir := t.TempDir()
	for i := range 1500 {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("d%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	names, capped, err := dispatchListDirs(dir)
	if err != nil || !capped || len(names) != 100 {
		t.Fatalf("%d names, capped %v, %v", len(names), capped, err)
	}
	acts := &menuDispatchActs{dirs: dispatchListDirs, mark: dispatchRepoMark, recent: func() []string { return nil }}
	rows, note := dispatchFolderMenu(acts, folderQuery{input: dir + "/d", home: "/nowhere"})
	if len(rows) != 100 || note != "showing first 100 entries: type more of the name" {
		t.Errorf("%d rows, note %q", len(rows), note)
	}
	// Under the cap nothing is said, files are not listed, and an empty folder is no error.
	small := t.TempDir()
	_ = os.Mkdir(filepath.Join(small, "only"), 0o755)
	_ = os.WriteFile(filepath.Join(small, "a-file"), []byte("secret"), 0o600)
	if names, capped, err := dispatchListDirs(small); err != nil || capped || !slices.Equal(names, []string{"only"}) {
		t.Errorf("a small folder: %q capped %v %v", names, capped, err)
	}
	if names, capped, err := dispatchListDirs(filepath.Join(small, "only")); err != nil || capped || len(names) != 0 {
		t.Errorf("an empty folder: %q capped %v %v", names, capped, err)
	}
	if _, _, err := dispatchListDirs(filepath.Join(small, "gone")); err == nil {
		t.Error("a missing folder listed without an error")
	}
	rows, note = dispatchFolderMenu(acts, folderQuery{input: filepath.Join(small, "gone") + "/", home: "/nowhere"})
	if len(rows) != 0 || note != "" {
		t.Errorf("a missing folder's menu: %d rows, note %q", len(rows), note)
	}
	if os.Getuid() != 0 { // a folder that cannot be opened says so
		_ = os.Chmod(filepath.Join(small, "only"), 0)
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(small, "only"), 0o755) })
		if _, note = dispatchFolderMenu(acts, folderQuery{input: filepath.Join(small, "only") + "/", home: "/nowhere"}); !strings.HasPrefix(note, "cannot be read: ") {
			t.Errorf("an unreadable folder's note: %q", note)
		}
	}
}

// Links: one that leads to a folder is a row, one that leads to itself, round in a circle or
// nowhere is none, and a link back up is one row however deep it is followed by hand. Nothing
// walks, so nothing loops.
func TestDispatchListDirsWithLinkLoops(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "real"), 0o755)
	for name, to := range map[string]string{"self": "self", "ping": "pong", "pong": "ping", "nowhere": "gone", "up": ".", "to-real": "real"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	done := make(chan []string, 1)
	go func() {
		at := dir
		var last []string
		for range 10 { // up/up/up/…: each level is one bounded read
			last, _, _ = dispatchListDirs(at)
			at = filepath.Join(at, "up")
		}
		done <- last
	}()
	select {
	case names := <-done:
		slices.Sort(names)
		if !slices.Equal(names, []string{"real", "to-real", "up"}) {
			t.Errorf("listed %q", names)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a link loop was followed")
	}
}

// A row's git mark is the folder's own .git and its HEAD file: a folder inside a checkout has none.
func TestDispatchRepoMarkAndNotDir(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	_ = os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, "inner"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/trunk\n"), 0o644)
	if branch, is := dispatchRepoMark(repo); branch != "trunk" || !is {
		t.Errorf("a checkout: %q %v", branch, is)
	}
	if branch, is := dispatchRepoMark(filepath.Join(repo, "inner")); branch != "" || is {
		t.Errorf("a folder inside one: %q %v", branch, is)
	}
	file := filepath.Join(dir, "a file")
	_ = os.WriteFile(file, nil, 0o600)
	if dispatchNotDir(repo) != "" || !strings.HasPrefix(dispatchNotDir(file), "a file, not a folder: ") || !strings.HasPrefix(dispatchNotDir(filepath.Join(dir, "gone")), "no such folder: ") {
		t.Errorf("notDir: %q %q %q", dispatchNotDir(repo), dispatchNotDir(file), dispatchNotDir(filepath.Join(dir, "gone")))
	}
}

// The folders tasks were started in are kept with the choice, the latest first, each once, a
// few of them, and one that is gone is not offered.
func TestDispatchRecentFolders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var dirs []string
	for range dispatchRecentMax + 2 {
		dirs = append(dirs, t.TempDir())
	}
	for _, dir := range dirs {
		if err := saveDispatchChoice(dispatchChoice{engine: "claude"}, dir); err != nil {
			t.Fatal(err)
		}
	}
	_ = saveDispatchChoice(dispatchChoice{engine: "claude", dir: dirs[4]}, "") // Save, with a folder chosen
	got := dispatchRecent()
	if len(got) != dispatchRecentMax || got[0] != dirs[4] || got[1] != dirs[len(dirs)-1] || slices.Contains(got[1:], dirs[4]) {
		t.Fatalf("recent: %q", got)
	}
	_ = os.Remove(got[1])
	if after := dispatchRecent(); slices.Contains(after, got[1]) || len(after) != dispatchRecentMax-1 {
		t.Errorf("a folder that is gone is still offered: %q", after)
	}
	if c := loadDispatchChoice(); c != (dispatchChoice{engine: "claude", dir: dirs[4]}) {
		t.Errorf("the choice beside them: %+v", c)
	}
}

// The models an engine was used with come from the usage index's rows: that engine's only, the
// latest day first and the most used within a day, ids a launch would take, a few of them.
func TestDispatchUsedModels(t *testing.T) {
	row := func(engine, model, day string, out int64) usageRow {
		return usageRow{usageKey: usageKey{Engine: engine, Model: model, Day: day}, usageTokens: usageTokens{Output: out}}
	}
	rows := []usageRow{
		row("claude", "acme/old", "2026-01-01", 900), row("claude", "acme/small", "2026-03-02", 10), row("claude", "acme/large", "2026-03-02", 50),
		row("claude", "acme/large", "2026-02-01", 5), row("claude", "<synthetic>", "2026-03-03", 1), row("claude", "", "2026-03-03", 1),
		row("codex", "acme/coder", "2026-03-03", 70),
	}
	if got := dispatchUsedModels("claude", rows); !slices.Equal(got, []string{"acme/large", "acme/small", "acme/old"}) {
		t.Errorf("claude: %q", got)
	}
	if got := dispatchUsedModels("codex", rows); !slices.Equal(got, []string{"acme/coder"}) {
		t.Errorf("codex: %q", got)
	}
	for i := range 20 {
		rows = append(rows, row("goose", fmt.Sprintf("acme/m%02d", i), "2026-03-01", int64(i)))
	}
	if got := dispatchUsedModels("goose", rows); len(got) != dispatchUsedMax || got[0] != "acme/m19" {
		t.Errorf("the cap: %q", got)
	}
	// With no index on the machine there is nothing used, and the aliases are the loop settings' own.
	t.Setenv("HOME", t.TempDir())
	if known := dispatchKnownModels("claude"); len(known.used) != 0 || !slices.Equal(known.aliases, []string{"fable", "opus", "sonnet", "haiku"}) {
		t.Errorf("known with no index: %+v", known)
	}
}
