package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobsYAMLDiff(t *testing.T) {
	// Validate patches independently of host Git settings and their availability.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, tc := range []struct {
		name, before, after string
	}{
		{"add", "", "jobs:\n    daily:\n"},
		{"delete", "jobs:\n    daily:\n", ""},
		{"edit", "mode: local-only\ntz: UTC\njobs:\n", "mode: local-only\ntz: America/Edmonton\njobs:\n"},
		{"newline", "jobs:", "jobs:\n"},
		{"remove newline", "jobs:\n", "jobs:"},
		{"separate hunks", "old\n" + strings.Repeat("unchanged\n", 30) + "old\n", "new\n" + strings.Repeat("unchanged\n", 30) + "new\n"},
		{"repeated lines", "a\nb\na\nb\nc\n", "b\na\nb\na\nc\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := []byte(tc.before), []byte(tc.after)
			diff := jobsYAMLDiff(before, after)
			root := t.TempDir()
			jobsTestOK(t, os.Mkdir(filepath.Join(root, ".partyline"), 0755))
			path := jobsYAMLPath(root)
			jobsTestOK(t, os.WriteFile(path, before, 0644))
			cmd := exec.Command("git", "apply", "--no-index", "-")
			cmd.Dir, cmd.Stdin = root, strings.NewReader(diff)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("invalid diff: %v\n%s\n%s", err, out, diff)
			}
			got, err := os.ReadFile(path)
			jobsTestOK(t, err)
			if string(got) != tc.after {
				t.Fatalf("applied diff: got %q, want %q", got, tc.after)
			}
			if tc.name == "edit" && (!strings.Contains(diff, " mode: local-only\n") || strings.Contains(diff, "-jobs:")) {
				t.Fatalf("unchanged lines marked as edits: %s", diff)
			}
			if tc.name == "separate hunks" && (strings.Count(diff, "@@ -") != 2 || strings.Count(diff, " unchanged\n") != 6) {
				t.Fatalf("missing bounded context hunks: %s", diff)
			}
		})
	}
	if diff := jobsYAMLDiff([]byte("same\n"), []byte("same\n")); diff != "" {
		t.Fatalf("unchanged diff: %s", diff)
	}
}

func TestJobsReviewDetectsChangesOutsideContext(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	path := jobsYAMLPath(m.rows[0].Repo)
	before, err := os.ReadFile(path)
	jobsTestOK(t, err)
	// Keep the concurrent edit farther from the changed job than the diff context.
	before = append(before, []byte(strings.Repeat("# spacer\n", 20))...)
	jobsTestOK(t, os.WriteFile(path, before, 0644))
	m = jobsTabPress(t, m, "e")
	m = jobsTabSetField(t, m, 4, "claude")
	m = jobsTabSetField(t, m, 5, "full") // claude runs only with full (no command filesystem sandbox)
	m = jobsTabPress(t, m, "enter")
	if m.err != nil {
		t.Fatal(m.err)
	}
	jobsTestOK(t, os.WriteFile(path, append(before, []byte("# concurrent edit\n")...), 0644))
	m = jobsTabPress(t, m, "enter")
	if m.err == nil || !strings.Contains(m.err.Error(), "changed") {
		t.Fatal("accepted concurrent edit outside diff context")
	}
}
