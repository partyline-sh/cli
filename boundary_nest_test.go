package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A folder that holds another boundary's folder is refused by add, with or without --to, naming
// the folder it holds; the same folder joins its own boundary.
func TestBoundaryAddRefusesAFolderHoldingAnotherBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dev := resolveDir(t.TempDir())
	secret := filepath.Join(dev, "secret")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"new", "loose", "--engines", "claude,codex", "--models", "*"},
		{"add", secret, "--engines", "claude", "--models", "anthropic/claude-x", "--name", "tight"},
	} {
		if _, errText := runBoundary("", args...); errText != "" {
			t.Fatalf("%v: %s", args, errText)
		}
	}
	before := mustRead(t, boundariesPath())
	for _, args := range [][]string{
		{"add", dev, "--to", "loose"},
		{"add", dev, "--engines", "claude", "--models", "*"},
	} {
		out, errText := runBoundary("", args...)
		if out != "" || !strings.Contains(errText, dev+" holds "+secret+", a folder of the boundary tight") {
			t.Errorf("%v: %q %q", args, out, errText)
		}
	}
	if mustRead(t, boundariesPath()) != before {
		t.Fatal("a refused add changed the file")
	}
	if b, err := boundaryFor(secret); err != nil || b == nil || b.Label != "tight" {
		t.Fatalf("the inner folder: %+v %v", b, err)
	}
	// Inside its own boundary's folder is not another boundary's.
	if _, errText := runBoundary("", "add", dev, "--to", "tight"); errText != "" {
		t.Fatalf("joining the boundary it holds: %s", errText)
	}
}

// When the file already holds a folder inside another boundary's folder (an older file, a hand
// edit), the nearest folder decides, whichever the file lists first, and for a marked repository
// above as well.
func TestBoundaryNearestFolderDecides(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dev := resolveDir(t.TempDir())
	secret := filepath.Join(dev, "secret")
	if err := os.MkdirAll(filepath.Join(secret, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	loose := boundary{Path: dev, Label: "loose", Engines: []string{"claude", "codex"}, Models: []string{"*"}}
	tight := boundary{Path: secret, Label: "tight", Engines: []string{"claude"}, Models: []string{"anthropic/claude-x"}}
	for _, order := range [][]boundary{{loose, tight}, {tight, loose}} {
		declareBoundaries(t, order...)
		for dir, want := range map[string]string{secret: "tight", filepath.Join(secret, "deep"): "tight", dev: "loose"} {
			if b, err := boundaryFor(dir); err != nil || b == nil || b.Label != want {
				t.Errorf("%s listed first: %s is in %+v (%v), want %s", order[0].Label, dir, b, err, want)
			}
		}
	}

	// The outer folder a repository carrying its boundary's marker.
	root, _, id := markedRepo(t)
	inner := filepath.Join(root, "secret")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{ID: id, Path: root, Label: "loose", Engines: []string{"claude"}, Models: []string{"*"}},
		boundary{Path: inner, Label: "tight", Engines: []string{"claude"}, Models: []string{"anthropic/claude-x"}})
	if b, err := boundaryFor(inner); err != nil || b == nil || b.Label != "tight" {
		t.Errorf("under a marked repository: %+v %v", b, err)
	}
	if b, err := boundaryFor(root); err != nil || b == nil || b.Label != "loose" {
		t.Errorf("the marked repository itself: %+v %v", b, err)
	}
}

// --to needs a name; two boundaries of one name are told apart by a command that works.
func TestBoundaryToNamesOneBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	one, two, three := resolveDir(t.TempDir()), resolveDir(t.TempDir()), resolveDir(t.TempDir())
	declareBoundaries(t, boundary{Path: one, Engines: []string{"claude"}, Models: []string{"*"}},
		boundary{Path: two, Label: "Finance", Engines: []string{"claude"}, Models: []string{"*"}},
		boundary{Path: three, Label: "FINANCE", Engines: []string{"claude"}, Models: []string{"*"}})
	extra := resolveDir(t.TempDir())
	if _, errText := runBoundary("", "add", extra, "--to", ""); !strings.Contains(errText, "no boundary name was given") {
		t.Fatalf("--to \"\": %q", errText)
	}
	_, errText := runBoundary("", "add", extra, "--to", "finance")
	fix := "`ptln boundary edit " + two + " --name <another name>`"
	if !strings.Contains(errText, "2 boundaries are named \"finance\"") || !strings.Contains(errText, fix) {
		t.Fatalf("two of one name: %q", errText)
	}
	if _, errText := runBoundary("", "edit", two, "--name", "Finance two"); errText != "" {
		t.Fatalf("the way out it names: %s", errText)
	}
	if _, errText := runBoundary("", "add", extra, "--to", "finance"); errText != "" {
		t.Fatalf("after renaming one: %s", errText)
	}
	if b, err := boundaryFor(extra); err != nil || b == nil || b.Label != "FINANCE" {
		t.Fatalf("joined %+v %v", b, err)
	}
}
