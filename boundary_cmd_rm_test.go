package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rm --boundary writes the file first and takes the markers out after: a marker that cannot be
// removed is named, with the command that clears it, and the message never says nothing changed
// when something did.
func TestBoundaryRmSaysWhatWasLeft(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	one, oneMarker, _ := markedRepo(t)
	two := resolveDir(initRepo(t))
	twoMarker := filepath.Join(two, ".git", boundaryMarkerName)
	if err := os.Remove(oneMarker); err != nil { // markedRepo declared it; start from a clean file
		t.Fatal(err)
	}
	_ = os.Remove(boundariesPath())
	_ = os.Remove(boundariesListPath())
	for _, args := range [][]string{
		{"new", "pair", "--engines", "claude", "--models", "*"},
		{"add", one, "--to", "pair"},
		{"add", two, "--to", "pair"},
	} {
		if _, errText := runBoundary("", args...); errText != "" {
			t.Fatalf("%v: %s", args, errText)
		}
	}
	real := boundaryMarkerRemove
	defer func() { boundaryMarkerRemove = real }()
	boundaryMarkerRemove = func(common string) error {
		if strings.HasPrefix(common, two) {
			return errors.New("refused by the test")
		}
		return real(common)
	}
	out, errText := runBoundary("", "rm", "--boundary", "pair")
	if !strings.Contains(out, "boundary removed: pair ("+one+", "+two+")") || strings.Contains(errText, "Nothing was changed") ||
		!strings.Contains(errText, "the marker in "+two+" could not be removed (refused by the test), so that repository refuses every launch until `ptln boundary rm "+two+"` is run again") {
		t.Fatalf("partial rm:\n%q\n%q", out, errText)
	}
	if _, err := os.Stat(oneMarker); !os.IsNotExist(err) {
		t.Fatal("the first marker is still there")
	}
	if _, err := os.Stat(twoMarker); err != nil {
		t.Fatal("the marker that could not be removed is gone")
	}
	if strings.Contains(mustRead(t, boundariesPath()), "pair") {
		t.Fatal("the file still lists the boundary")
	}
	if _, err := boundaryFor(two); err == nil {
		t.Fatal("the repository with the marker left is not refused")
	}
	boundaryMarkerRemove = real
	if out, errText := runBoundary("", "rm", two); errText != "" || !strings.Contains(out, "boundary marker removed from "+two) {
		t.Fatalf("the command it names: %q %q", out, errText)
	}
}
