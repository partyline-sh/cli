package main

import (
	"strings"
	"testing"
)

// A restart from the menu that the boundary refuses comes back to the screen as a line: nothing is
// written to stderr or posted as a notice about the saved set, and the session runs on.
func TestBoundaryMenuRestartRefusalStaysOnScreen(t *testing.T) {
	dir := secureBoundary(t, "opencode")
	var reported []error
	real := reportLaunchRefused
	reportLaunchRefused = func(refused ...error) { reported = append(reported, refused...) }
	defer func() { reportLaunchRefused = real }()
	sp := Spec{Argv: []string{"claude"}, Dir: dir, Engine: "claude"}
	err := (&tmuxSessionTarget{pane: "%9", quiet: true}).reattach(&sp)
	if err == nil || len(reported) != 0 {
		t.Fatalf("quiet reattach: %v, reported %v", err, reported)
	}
	if err := (&tmuxSessionTarget{pane: "%9"}).reattach(&sp); err == nil || len(reported) != 1 {
		t.Fatalf("a reattach outside the menu is still reported: %v %v", err, reported)
	}
	if strings.Contains(err.Error(), "saved set") {
		t.Fatalf("the refusal speaks of the saved set: %v", err)
	}
}
