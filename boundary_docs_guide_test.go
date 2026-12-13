package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every command in the guide's own code blocks is run, in order, against a scratch repository
// with a stand-in opencode on PATH. The policy that results is the one the guide describes: the
// boundary exists and `check` names it, an engine that is not listed is refused with the words
// the guide prints, the listed one reaches the stand-in with no model added, and `rm` removes it.
// A command the test cannot run fails it.
func TestBoundaryGuideCommandsWork(t *testing.T) {
	modelTmux(t, "ptln-test-boundary-guide")
	opencodeVersion(t, 2)
	home := resolveDir(os.Getenv("HOME"))
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "work", "secure-api")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "init", "-q")
	if err := os.MkdirAll(filepath.Join(home, "work", "secure-web"), 0o700); err != nil { // the folder the guide adds to the boundary
		t.Fatal(err)
	}
	guide := strings.ReplaceAll(readDoc(t, "boundaries"), "\\`", "`")
	shown := func(text string) string { return strings.ReplaceAll(text, repo, "/Users/you/work/secure-api") }

	var ran, added, checked, refused, started, removed int
	for _, block := range docCodeBlock.FindAllStringSubmatch(guide, -1) {
		if !strings.Contains(block[1], "terminal") {
			// The project file the guide tells the reader to write is written as the guide has it.
			if strings.HasPrefix(block[2], "{") && strings.Contains(block[2], `"model"`) {
				if err := os.WriteFile(filepath.Join(repo, "opencode.json"), []byte(block[2]), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(block[2]), "\n") {
			words := shellWords(line)
			for i, w := range words {
				if strings.HasPrefix(w, "~/") {
					words[i] = filepath.Join(home, w[2:])
				}
			}
			if len(words) < 3 || words[0] != "ptln" {
				t.Fatalf("the guide has a command this test cannot run: %s", line)
			}
			ran++
			switch words[1] {
			case "boundary":
				var out bytes.Buffer
				if err := boundaryCmd(words[2:], strings.NewReader(""), &out); err != nil {
					t.Fatalf("%s: %v", line, err)
				}
				b, err := boundaryFor(repo)
				switch words[2] {
				case "add":
					added++
					if err != nil || b == nil || b.Path != repo {
						t.Fatalf("after %q the repository is not a boundary: %v %v", line, b, err)
					}
					if !strings.Contains(line, "--to") && !strings.Contains(guide, strings.TrimSpace(shown(out.String()))) {
						t.Errorf("the guide does not show what `add` prints:\n%s", shown(out.String()))
					}
				case "new":
					if err != nil || b == nil || !strings.HasPrefix(out.String(), "boundary added, with no folder yet:\n") {
						t.Fatalf("after %q: %v %v\n%s", line, b, err, out.String())
					}
				case "check":
					checked++
					if !strings.HasPrefix(out.String(), repo+" is in the boundary "+repo) {
						t.Errorf("%s:\n%s", line, out.String())
					}
					// The limits check prints are printed as the guide shows them.
					for _, said := range []string{readBlockHandCopies, readBlockNoRecord, "--add-dir"} {
						if !strings.Contains(out.String(), said) || !strings.Contains(guide, strings.TrimSpace(said)) {
							t.Errorf("check and the guide do not both say %q:\n%s", said, out.String())
						}
					}
				case "ls":
					if !strings.HasPrefix(out.String(), repo) {
						t.Errorf("%s:\n%s", line, out.String())
					}
				case "edit":
					if err != nil || b == nil {
						t.Fatalf("after %q: %v %v", line, b, err)
					}
				case "rm":
					removed++
					if err != nil || b != nil {
						t.Fatalf("after %q the repository is still a boundary: %v %v", line, b, err)
					}
				default:
					t.Fatalf("the guide has a command this test cannot run: %s", line)
				}
			case "new":
				b, err := boundaryFor(repo)
				if err != nil || b == nil {
					t.Fatalf("%q is run with no boundary declared: %v", line, err)
				}
				_ = os.Remove(os.Getenv("OPENCODE_ARGS"))
				err = guideNew(words[2:])
				if !b.allowsEngine(words[2]) {
					refused++
					if err == nil {
						t.Fatalf("%q started an engine the boundary does not list", line)
					}
					if said := shown("ptln: " + err.Error()); !strings.Contains(guide, said) {
						t.Errorf("the guide does not show the refusal of %q:\n%s", line, said)
					}
					continue
				}
				started++
				if err != nil {
					t.Fatalf("%s: %v", line, err)
				}
				if got := strings.Fields(waitFile(t, os.Getenv("OPENCODE_ARGS"))); len(got) != 0 {
					t.Errorf("%q reached the engine with %q; the guide says partyline passes no model", line, got)
				}
			default:
				t.Fatalf("the guide has a command this test cannot run: %s", line)
			}
		}
	}
	if added == 0 || checked == 0 || refused == 0 || started == 0 || removed == 0 {
		t.Fatalf("of the guide's %d commands: %d add, %d check, %d refused launch, %d started launch, %d rm", ran, added, checked, refused, started, removed)
	}
}
