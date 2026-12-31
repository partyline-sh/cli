package main

import (
	"os"
	"strings"
	"testing"
)

// Every dispute screen's d and f lines describe what the real decision handler then does: each
// fixture is built fresh for each key, the key's decision goes through loopDecideDispute, and the
// run must end where the line said, in words the line used.
func TestGateDisputeLinesMatchTheHandler(t *testing.T) {
	fixtures := []struct {
		name string
		make func(t *testing.T) *loopRun
		// words each line must hold, by action, for the state it promises
		words map[string][]string
	}{
		{"normal", func(t *testing.T) *loopRun { return gateFixtureDispute(t, "d1d1d1", 2) },
			map[string][]string{"dismiss": {"Accept the risk and carry on", "4 rounds left"}, "fix": {"One more round", "return the error from Write", "4 rounds left"}}},
		{"no rounds left", func(t *testing.T) *loopRun { return gateFixtureDispute(t, "d3d3d3", loopMaxRounds) },
			map[string][]string{"dismiss": {"the loop still stops", "fails"}, "fix": {"No round left", "fails", "nothing is fixed"}}},
		{"still open after 3 reviews", func(t *testing.T) *loopRun { return gateFixtureStillOpen(t, "d4d4d4") },
			map[string][]string{"dismiss": {"Accept the risk and carry on", "2 rounds left"}, "fix": {"One more round", "2 rounds left"}}},
		{"deferred, more waiting", func(t *testing.T) *loopRun { return gateFixtureDeferred(t, "d2d2d2", "e2e2e2", false, true) },
			map[string][]string{"dismiss": {"next deferred finding"}, "fix": {"next deferred finding"}}},
		{"deferred, the last", func(t *testing.T) *loopRun { return gateFixtureDeferred(t, "d5d5d5", "e5e5e5", false, false) },
			map[string][]string{"dismiss": {"the batch is done", "nothing more is built"}, "fix": {"The builder fixes it"}}},
		{"deferred, the batch ended", func(t *testing.T) *loopRun { return gateFixtureDeferred(t, "d6d6d6", "e6e6e6", true, false) },
			map[string][]string{"dismiss": {"Recorded for follow-up; nothing runs now"}, "fix": {"Recorded for follow-up; nothing runs now"}}},
	}
	for _, fx := range fixtures {
		for _, action := range []string{"dismiss", "fix"} {
			t.Run(fx.name+"/"+action, func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				r := fx.make(t)
				s := screenOf(t, r)
				c := choiceOf(s, action)
				if c == nil || c.then == "" {
					t.Fatalf("no %s choice with an outcome: %+v", action, s.Choices)
				}
				text := c.Label + " " + c.Line
				for _, w := range fx.words[action] {
					if !strings.Contains(text, w) {
						t.Errorf("%s says %q, which lacks %q", action, text, w)
					}
				}
				if err := loopDecideDispute(r.ID, s.Finding, action); err != nil {
					t.Fatal(err)
				}
				after, _ := loadLoopRun(r.ID)
				if after.State != c.then {
					t.Errorf("%s promised %s (%q); the handler left the run %s (%s)", action, c.then, text, after.State, after.Note)
				}
				switch c.then {
				case loopFailed:
					if !strings.Contains(text, "fails") {
						t.Errorf("the run fails but the line does not say so: %q", text)
					}
				case loopPRReady:
					if !strings.Contains(text, "nothing runs now") && !strings.Contains(text, "nothing more is built") {
						t.Errorf("nothing more runs but the line does not say so: %q", text)
					}
				case loopAwaitYou:
					if !strings.Contains(text, "put to you") {
						t.Errorf("the next finding waits for the person but the line does not say so: %q", text)
					}
				}
			})
		}
	}
}

// The still-open screen says what the record holds: the limit, the agreement, the builder's word
// and the findings each review left, the round whose checks failed as "checks".
func TestGateStillOpenScreen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := screenOf(t, gateFixtureStillOpen(t, "d4d4d4"))
	var text []string
	for _, l := range s.Sections[0].Lines {
		text = append(text, l.Label+" "+l.Text)
	}
	all := strings.Join(text, "\n")
	for _, want := range []string{"Still open after 3 reviews.", "agreed it blocks", "The builder says: the size check after export catches a short file.", "each review left, oldest first: 2 · checks · 1 · 1."} {
		if !strings.Contains(all, want) {
			t.Errorf("still-open WHAT HAPPENED lacks %q:\n%s", want, all)
		}
	}
	// Without an agree answer or a builder dispute on record, neither is claimed.
	t.Setenv("HOME", t.TempDir())
	r := gateFixtureStillOpen(t, "d7d7d7")
	writeLoopJSON(r.ID, "review-a3-2-claude.json", loopReview{Engine: "claude"})
	_ = os.WriteFile(loopFile(r.ID, "ready-4.md"), []byte("# Report\n"), 0o600)
	s = screenOf(t, r)
	for _, l := range s.Sections[0].Lines {
		if strings.Contains(l.Text, "agreed") || strings.Contains(l.Text, "The builder says") {
			t.Errorf("claimed without a record: %q", l.Text)
		}
	}
	if got := suggestedOf(s); got != "" {
		t.Errorf("suggested %q with no builder dispute on record", got)
	}
}
