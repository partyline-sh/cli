package main

import (
	"encoding/json"
	"testing"
	"time"
)

// What the board page reads besides the terminal board's columns: counts, ages, states in words
// with their colour, how a finished card ended, and how long Done keeps it.
func TestBoardPageFields(t *testing.T) {
	useTheme(t, "Midnight")
	items := sampleBacklog()
	boardBacklog(t, items...)
	prevRows := boardRows
	t.Cleanup(func() { boardRows = prevRows })
	boardRows = func(now time.Time) []tabRow {
		rows := sampleTabRows(now)
		rows = append(rows,
			tabRow{Section: tabDone, RunID: "s1", Repo: "secfix", Project: "secfix", Title: "stopped one", State: loopStopped, Age: 2 * time.Hour},
			tabRow{Section: tabDone, RunID: "f1", Repo: "secfix", Project: "secfix", Title: "failed one", State: loopFailed, Age: 5 * time.Hour},
			tabRow{Section: tabDone, RunID: "m1", Repo: "touchid", Project: "touchid", Title: "merged one", State: loopPRReady, PR: 7, PRState: "merged", Age: time.Hour},
			// Revising for longer than the quiet time: the terminal says "revising brief", and so does the page.
			tabRow{Section: tabInProgress, RunID: "r1", Repo: "secfix", Project: "secfix", Title: "revising one", State: loopRevising, Round: 2, OpenP1: 1, Age: 40 * time.Minute})
		return tabWithBacklog(rows)
	}
	w := newWebFixture(t)
	cookie := w.open()
	res, body := w.do(webAsk{path: "/api/board", cookie: cookie})
	var got struct {
		Columns  []boardColumn `json:"columns"`
		DoneDays int           `json:"done_days"`
	}
	if res.StatusCode != 200 || json.Unmarshal([]byte(body), &got) != nil || len(got.Columns) != int(tabSections) {
		t.Fatalf("/api/board: %d %q", res.StatusCode, body)
	}
	if got.DoneDays != 3 {
		t.Errorf("done_days = %d", got.DoneDays)
	}
	cards := map[string]boardCard{}
	for _, c := range got.Columns {
		if c.Count != len(c.Cards) {
			t.Errorf("%s: count %d, %d cards", c.Name, c.Count, len(c.Cards))
		}
		for _, card := range c.Cards {
			cards[card.Title] = card
		}
	}
	for title, want := range map[string]struct{ status, kind, outcome, age string }{
		"Batch of 15 steps":                {"approve", "accent", "", "2m"},
		"the watcher":                      {"reviewing · 2 of 3 done", "work", "", "8m"},
		"Approve with Touch ID on a Mac":   {"building · round 2 · 2 open P1", "warn", "", "4m"},
		"chat as a popup, with pin-as-tab": {"step 4 of 15", "neutral", "", ""},
		"the Loops tab":                    {"PR #1441 ready", "ok", "ready", "3h"},
		"merged one":                       {"PR #7 merged", "ok", "merged", "1h"},
		"stopped one":                      {"stopped", "neutral", "stopped", "2h"},
		"failed one":                       {"failed", "fail", "failed", "5h"},
		"revising one":                     {"revising brief", "neutral", "", "40m"},
	} {
		c, ok := cards[title]
		if !ok {
			t.Errorf("no card %q", title)
			continue
		}
		if c.Status != want.status || c.Kind != want.kind || c.Outcome != want.outcome || c.Age != want.age {
			t.Errorf("%s: status %q kind %q outcome %q age %q, want %+v", title, c.Status, c.Kind, c.Outcome, c.Age, want)
		}
	}
	for _, c := range got.Columns[tabBacklog].Cards {
		if c.Project == "" || c.Status == "" || c.Kind == "" || c.Age == "" {
			t.Errorf("backlog card without project, state or age: %+v", c)
		}
	}
}
