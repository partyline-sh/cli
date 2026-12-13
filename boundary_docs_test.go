package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const docsRoot = "web/src/app/(marketing)/docs"

var (
	docHeading   = regexp.MustCompile(`(?m)^#{1,3} (.+)$`)
	docCodeBlock = regexp.MustCompile("(?s)<CodeBlock([^>]*)>\\{`(.*?)`\\}</CodeBlock>")
	docTestName  = regexp.MustCompile("`(Test[A-Za-z0-9]+)`")
)

func readDoc(t *testing.T, page string) string {
	t.Helper()
	needWeb(t)
	b, err := os.ReadFile(filepath.Join(docsRoot, page, "page.mdx"))
	if err != nil {
		t.Fatalf("the %s guide is missing: %v", page, err)
	}
	return string(b)
}

// docSection is the text under a heading, up to the next heading of any level.
func docSection(doc, heading string) (string, bool) {
	for _, m := range docHeading.FindAllStringSubmatchIndex(doc, -1) {
		if doc[m[2]:m[3]] != heading {
			continue
		}
		rest := doc[m[1]:]
		if next := docHeading.FindStringIndex(rest); next != nil {
			rest = rest[:next[0]]
		}
		return strings.TrimSpace(rest), true
	}
	return "", false
}

// The three guides exist with their sections, none of them empty; they are in the docs
// navigation and the sitemap; and "What a boundary does not do" states each limit and names, for
// each behaviour, a test that exists.
func TestBoundaryDocsExist(t *testing.T) {
	needWeb(t)
	pages := map[string][]string{
		"boundaries": {"What a boundary is", "Set one up", "Start a session and choose its model", "What Partyline turns off inside one",
			"Loops are not available inside a boundary yet", "How other sessions are kept out", "ptln boundary check", "Removing or changing one", "What a boundary does not do"},
		"opencode-private-provider": {"The provider entry", "The key", "The model, in a data boundary", "What is checked"},
		"phone-access":              {"Turn a session on or off", "What a shell grant means", "What turning access off stops", "Data boundaries"},
	}
	nav, err := os.ReadFile(filepath.Join(docsRoot, "layout.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	sitemap, err := os.ReadFile("web/src/app/sitemap.ts")
	if err != nil {
		t.Fatal(err)
	}
	for page, headings := range pages {
		doc := readDoc(t, page)
		for _, h := range headings {
			text, ok := docSection(doc, h)
			if !ok {
				t.Errorf("%s has no section %q", page, h)
			} else if text == "" {
				t.Errorf("%s: the section %q is empty", page, h)
			}
		}
		for _, m := range docHeading.FindAllStringSubmatch(doc, -1) {
			if text, _ := docSection(doc, m[1]); text == "" {
				t.Errorf("%s: the section %q is empty", page, m[1])
			}
		}
		if route := `"/docs/` + page + `"`; !bytes.Contains(nav, []byte(route)) || !bytes.Contains(sitemap, []byte(route)) {
			t.Errorf("%s is missing from the docs navigation or the sitemap", page)
		}
	}
	limits, _ := docSection(readDoc(t, "boundaries"), "What a boundary does not do")
	for _, phrase := range []string{
		"Sessions not started by Partyline are not controlled", "Sessions already running keep their access until they are restarted",
		"An allowed MCP server is sent whatever the session gives it", "Only the model's id is checked, not where it is served from",
		"Hooks and loop check commands are your own commands", "A shell turned on for the phone can reach everything your computer account can",
		"opencode's model comes from the project's own `opencode.json`", "Codex jobs are refused while a boundary exists",
		"On Linux the read block is refused until it is measured", "Loops inside a boundary are refused in this version",
		"`ptln chat` does not work from a Codex session while a boundary exists", "run in Claude's sandbox", "`default` permission mode",
		"it is not network egress control",
		"The opencode mark is by folder", "a pane in a subfolder gets none", "first full id seen that contains the alias's word",
		"A copy of a boundary's files you make yourself is not known in advance", "Codex and opencode keep every session in shared stores",
		"Partyline's chat room file, loop folders and job records are not blocked", "Your own Claude settings files are not rewritten",
		"can weaken the Bash half of the block", "`config.toml` turns the sandbox off", "Claude's restricted mode, which Partyline relies on and has not measured",
		"sessions Partyline has no record of cannot be listed", "removed, not sent",
	} {
		if !strings.Contains(limits, phrase) {
			t.Errorf("\"What a boundary does not do\" does not say: %s", phrase)
		}
	}
	// What the guide once claimed and is not so.
	guide := readDoc(t, "boundaries")
	for _, overclaim := range []string{"a launch it cannot vouch for", "so that file must name an allowed one", "cannot read the boundary's files, its worktrees or Partyline's copies"} {
		if strings.Contains(guide, overclaim) {
			t.Errorf("the guide still says %q", overclaim)
		}
	}
	for _, phrase := range []string{"`opencode attach`, `opencode serve` and `opencode web` are refused", "`opencode --continue`", "Claude's transcript folders",
		"`cd /tmp && ptln chat send`", "A reaction to a withheld message is withheld", "recovered only into a folder inside the boundary",
		"`sandbox.excludedCommands`", "`--add-dir`", "`-c features.*`", "an image (`-i`) inside a boundary"} {
		if !strings.Contains(guide, phrase) {
			t.Errorf("the guide does not say %s", phrase)
		}
	}
	if marker, _ := docSection(readDoc(t, "boundaries"), "What a boundary is"); !strings.Contains(marker, ".git/partyline-boundary") || !strings.Contains(marker, "never committed") {
		t.Error("the guide does not say where the marker file is written and that it is never committed")
	}
	tests, _ := filepath.Glob("*_test.go")
	var source bytes.Buffer
	for _, f := range tests {
		b, _ := os.ReadFile(f)
		source.Write(b)
	}
	cited := docTestName.FindAllStringSubmatch(limits, -1)
	if len(cited) < 10 {
		t.Errorf("the limits cite %d tests", len(cited))
	}
	for _, m := range cited {
		if !bytes.Contains(source.Bytes(), []byte("func "+m[1]+"(t *testing.T)")) {
			t.Errorf("the limits cite %s, which is not a test in this package", m[1])
		}
	}
}

// shellWords splits a command line as a shell would for the guide's commands: spaces, and
// single or double quotes.
func shellWords(line string) []string {
	var words []string
	var word strings.Builder
	quote, open := rune(0), false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, open = r, true
		case r == ' ':
			if open || word.Len() > 0 {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteRune(r)
		}
	}
	if open || word.Len() > 0 {
		words = append(words, word.String())
	}
	return words
}

// guideNew is `ptln new` as llmsNew runs it, up to the launch: the same checks, the same spec,
// and tmuxMerge in place of attaching a terminal.
func guideNew(args []string) error {
	n := parseNewArgs(args)
	if err := n.check(); err != nil {
		return err
	}
	dir := n.pos[1]
	if bin := launcherEngineBin(n.pos[0]); bin != "" {
		if ask, err := startOnModel(Spec{Label: n.pos[0], Argv: []string{bin}, Dir: dir}, n.model); err == nil {
			if err := boundaryAllowsLaunch(&ask); err != nil {
				return err
			}
		}
	}
	spec, err := newSessionSpec(n.pos[0], dir, "", n.worktree, n.goal, n.withState, n.noThread, n.keepGoing)
	if err != nil {
		return err
	}
	if spec, err = startOnModel(spec, n.model); err != nil {
		return err
	}
	_, err = tmuxMerge([]Spec{spec})
	return err
}
