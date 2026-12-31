package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

var updateGateScreens = flag.Bool("update-gate-screens", false, "rewrite testdata/gate-*.golden")

// gateScreenFixtures is every screen the approval popup draws in the new shape, by golden name.
var gateScreenFixtures = []struct {
	name string
	make func(t *testing.T) *loopRun
}{
	{"approve-loop", func(t *testing.T) *loopRun { return gateFixtureRun(t, "a1a1a1", loopAwaiting, 0) }},
	{"approve-batch-open", func(t *testing.T) *loopRun {
		return gateFixtureBatch(t, "a2a2a2", "b2b2b2", 2, map[int]int{1: 3, 2: 1}, false, false)
	}},
	{"approve-batch-clear", func(t *testing.T) *loopRun {
		return gateFixtureBatch(t, "a3a3a3", "b3b3b3", 2, map[int]int{1: 2, 2: 0}, false, false)
	}},
	{"approve-batch-edited", func(t *testing.T) *loopRun {
		return gateFixtureBatch(t, "a4a4a4", "b4b4b4", 2, map[int]int{1: 0}, false, true)
	}},
	{"approve-batch-edited-reviewed", func(t *testing.T) *loopRun {
		return gateFixtureBatch(t, "a5a5a5", "b5b5b5", 2, map[int]int{1: 0, 2: 0}, false, true)
	}},
	{"approve-batch-disputed", func(t *testing.T) *loopRun {
		return gateFixtureBatch(t, "a6a6a6", "b6b6b6", 1, map[int]int{1: 0}, true, false)
	}},
	{"dispute", func(t *testing.T) *loopRun { return gateFixtureDispute(t, "d1d1d1", 2) }},
	{"dispute-arbiter", func(t *testing.T) *loopRun { return gateFixtureDeferred(t, "d2d2d2", "e2e2e2", false, true) }},
	{"dispute-no-rounds", func(t *testing.T) *loopRun { return gateFixtureDispute(t, "d3d3d3", loopMaxRounds) }},
	{"still-open", func(t *testing.T) *loopRun { return gateFixtureStillOpen(t, "d4d4d4") }},
	{"stopped", func(t *testing.T) *loopRun { return gateFixtureStopped(t, "f1f1f1", "") }},
	{"stopped-batch-standing", func(t *testing.T) *loopRun { return gateFixtureStopped(t, "f2f2f2", "e3e3e3") }},
}

// gateScreenModel is the popup open on r's own screen at w x h.
func gateScreenModel(t *testing.T, r *loopRun, w, h int) gateModel {
	t.Helper()
	m, _ := fakeGate(t, []*loopRun{r}, nil)
	nm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return nm.(gateModel)
}

// Every screen at the popup's two sizes, in both themes: it fits, and it reads as recorded.
func TestGateScreenGoldens(t *testing.T) {
	for _, theme := range []string{"Midnight", "Daylight"} {
		for _, fx := range gateScreenFixtures {
			for _, size := range [][2]int{{120, 38}, {80, 24}} {
				useTheme(t, theme)
				r := fx.make(t)
				m := gateScreenModel(t, r, size[0], size[1])
				raw := m.View().Content
				if n := strings.Count(raw, "\n") + 1; n > size[1] {
					t.Errorf("%s at %dx%d: %d lines", fx.name, size[0], size[1], n)
				}
				for _, line := range strings.Split(raw, "\n") {
					if xansi.StringWidth(line) > size[0] {
						t.Errorf("%s at %dx%d: a line of %d cells", fx.name, size[0], size[1], xansi.StringWidth(line))
					}
				}
				got := gateANSI.ReplaceAllString(raw, "")
				golden := fmt.Sprintf("testdata/gate-%s-%s-%dx%d.golden", fx.name, theme, size[0], size[1])
				if *updateGateScreens {
					_ = os.WriteFile(golden, []byte(got), 0o644)
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatalf("%v (generate with -update-gate-screens)", err)
				}
				if got != string(want) {
					t.Errorf("%s changed:\n%s", golden, got)
				}
			}
		}
	}
}

// screenOf is r's screen as the popup reads it.
func screenOf(t *testing.T, r *loopRun) *gateScreen {
	t.Helper()
	s := gateInfoFor(r, "tab 12 claude").screen
	if s == nil {
		t.Fatalf("no screen for %s (%s)", r.ID, r.State)
	}
	return s
}

func choiceOf(s *gateScreen, action string) *gateChoice {
	for i := range s.Choices {
		if s.Choices[i].Action == action {
			return &s.Choices[i]
		}
	}
	return nil
}

func suggestedOf(s *gateScreen) string {
	for _, c := range s.Choices {
		if c.Suggested != "" {
			return c.Action + ": " + c.Suggested
		}
	}
	return ""
}

// The approve screens keep the check commands on the first screen, and approve is suggested only
// for a batch whose shown briefs were read and left nothing open or disputed.
func TestGateScreenFacts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, fx := range gateScreenFixtures[:6] {
		r := fx.make(t)
		whole := gateWhole(gateScreenModel(t, r, 120, 38))
		for _, want := range []string{"WHAT RUNS", "$ go test ./...", "$ make lint", "WHAT TO DO", "a  Approve"} {
			if !strings.Contains(whole, want) {
				t.Errorf("%s lacks %q:\n%s", fx.name, want, whole)
			}
		}
	}
	for name, want := range map[string]string{
		"approve-loop": "", "approve-batch-open": "", "approve-batch-clear": "approve: reviewers found nothing open",
		"approve-batch-edited": "", "approve-batch-edited-reviewed": "approve: reviewers found nothing open", "approve-batch-disputed": "",
		"dispute": "dismiss: the builder suggests this", "dispute-arbiter": "fix: the arbiter suggests this",
		"still-open": "dismiss: the builder suggests this",
	} {
		for _, fx := range gateScreenFixtures {
			if fx.name == name {
				if got := suggestedOf(screenOf(t, fx.make(t))); got != want {
					t.Errorf("%s suggests %q, want %q", name, got, want)
				}
			}
		}
	}
}

// The suggested row is drawn in the success colour and the keys in the focus colour, in both
// themes; it is not selected for the person, whose key still asks for the code.
func TestGateSuggestedRowIsHighlighted(t *testing.T) {
	for _, theme := range []string{"Midnight", "Daylight"} {
		useTheme(t, theme)
		r := gateFixtureBatch(t, "a3a3a3", "b3b3b3", 1, map[int]int{1: 0}, false, false)
		m := gateScreenModel(t, r, 120, 38)
		st := gateStyle{tmuxTheme()}
		raw := m.View().Content
		if !strings.Contains(raw, st.fg(st.th.Success).Bold(true).Render("Approve the batch")) {
			t.Errorf("%s: the suggested label is not in the success colour", theme)
		}
		if !strings.Contains(raw, st.fg(st.th.Focus).Bold(true).Render("a")) {
			t.Errorf("%s: the key is not in the focus colour", theme)
		}
		if m = gateKeys(m, "a"); m.mode != gateConfirm {
			t.Errorf("%s: a on a suggested approve did not ask for the code", theme)
		}
	}
}

// Text from models cannot reach the terminal as an escape sequence through any new field: the
// screen's strings are made safe, and the popup draws no control character from them.
func TestGateScreenNeutralisesModelText(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := gateFixtureRun(t, "c9c9c9", loopAwaitYou, 2)
	evil := "x\x1b[2J\x1b]52;c;aGk=\x07y\nWHY IT NEEDS YOU forged"
	f := gateFixtureFinding("F2-1", "codex"+evil, "dispute"+evil)
	f.Claim, f.Fix, f.Quote, f.File = "claim"+evil, "fix"+evil, "quote"+evil, "file"+evil
	writeLoopJSON(r.ID, "dispute.json", f)
	_ = os.WriteFile(loopFile(r.ID, "brief-1.md"), []byte("# Title"+evil+"\n## Goal\nGoal"+evil+"\n"), 0o600)
	s := screenOf(t, r)
	var all []string
	all = append(all, s.Heading, s.Where, s.Finding)
	for _, sec := range s.Sections {
		for _, l := range sec.Lines {
			all = append(all, l.Label, l.Text)
		}
	}
	for _, c := range append(s.Choices, s.Footer...) {
		all = append(all, c.Label, c.Line, c.Suggested, c.Target)
	}
	for _, v := range all {
		if strings.ContainsAny(v, "\x1b\x07\n\r") {
			t.Errorf("unsafe screen text %q", v)
		}
	}
	m := gateScreenModel(t, r, 120, 38)
	for _, view := range []string{m.View().Content, gateKeys(m, "v").View().Content} {
		if strings.Contains(view, "\x1b[2J") || strings.Contains(view, "\x1b]52") || strings.Contains(view, "\x07") {
			t.Error("an escape sequence from model text reached the screen")
		}
	}
	// On the screen itself a newline in a claim or dispute cannot start a line of its own. (The v
	// screen shows the brief as the markdown it is, a line per line.)
	for _, line := range strings.Split(plain(m), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "WHY IT NEEDS YOU forged") {
			t.Errorf("model text forged a section heading: %q", line)
		}
	}
}

// v keeps its meaning: from an approval the full brief; from a dispute the finding's evidence and
// then the full brief, in one scrolling screen.
func TestGateDetailsShowEvidenceThenBrief(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := gateKeys(gateScreenModel(t, gateFixtureRun(t, "a1a1a1", loopAwaiting, 0), 120, 90), "v")
	if v := plain(m); !strings.Contains(v, "FULL BRIEF") || !strings.Contains(v, "Export tickets as CSV.") || strings.Contains(v, "export/csv.go") {
		t.Errorf("v on an approval:\n%s", v)
	}
	m = gateKeys(gateScreenModel(t, gateFixtureDispute(t, "d1d1d1", 2), 120, 90), "v")
	v := strings.Join(strings.Fields(plain(m)), " ")
	order := []string{"F2-1", "export/csv.go:42", "w.Write(row)", "a disk that fills during export", "return the error from Write", "The caller checks the file size", "FULL BRIEF", "Export tickets as CSV."}
	at := 0
	for _, want := range order {
		i := strings.Index(v[at:], want)
		if i < 0 {
			t.Fatalf("v on a dispute lacks %q after position %d:\n%s", want, at, v)
		}
		at += i
	}
}
