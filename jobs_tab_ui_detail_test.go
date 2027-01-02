package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func jobsDetailFixture(t *testing.T) jobsTabModel {
	t.Helper()
	m := jobsOverviewFixture()
	m.screen = 3
	m.sel = 0
	m.jobID = m.rows[0].Def.ID()
	m.rows[0].Active = nil
	m.rows[0].Def.Job.State = true
	m.runs = []jobs.Run{{ID: "run-brief", JobID: m.jobID, Started: m.now.Add(-time.Hour), Ended: m.now.Add(-58 * time.Minute), State: jobs.Succeeded, Slot: "schedule", StateNote: "updated", Result: &jobs.Result{Summary: "Three items ready for review."}, Notify: &jobs.Delivery{Status: "delivered"}}}
	m.detail = jobsDetail{items: []string{"ITEM-42 Example finding", "Second finding"}, files: []jobsMemoryFile{{"agent/notes.txt", 120, m.now.Add(-time.Hour)}, {"human/feedback.jsonl", 80, m.now.Add(-2 * time.Hour)}}}
	return m
}
func TestJobsTabUIDetailGolden(t *testing.T) {
	for _, size := range [][2]int{{120, 38}, {80, 24}} {
		m := jobsDetailFixture(t)
		m = m.sized(size[0], size[1])
		got := ansix.Strip(m.View().Content)
		path := fmt.Sprintf("testdata/jobs-detail-%dx%d.golden", m.w, m.winH)
		if *updateLoopsTab {
			jobsTestOK(t, os.WriteFile(path, []byte(got), 0644))
		}
		want, err := os.ReadFile(path)
		jobsTestOK(t, err)
		if got != string(want) {
			t.Fatalf("%s changed:\n%s", path, got)
		}
		if len(strings.Split(got, "\n")) > m.winH {
			t.Fatal("height overflow")
		}
		for _, line := range strings.Split(got, "\n") {
			if ansix.StringWidth(line) > m.w {
				t.Fatal("width overflow")
			}
		}
	}
}
func TestJobsTabUIDetailBriefing(t *testing.T) {
	m := jobsDetailFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "brief.md")
	jobsTestOK(t, os.WriteFile(path, []byte("### ITEM-42 Example\n\x1b[31mRed\x1b[0m\x1b]52;c;secret\a\n"+strings.Repeat("text\n", 80)), 0600))
	m.runs[0].Result.Artifacts = []string{filepath.Join(dir, "other.txt"), path}
	m.detail = m.loadJobDetail(m.runs)
	if len(m.detail.items) != 1 || m.detail.items[0] != "ITEM-42 Example" {
		t.Fatalf("headings: %#v", m.detail.items)
	}
	m, cmd := jobsTabKey(m, "b")
	if cmd != nil || m.detail.mode != "artifacts" || m.detail.pick != 1 {
		t.Fatal("picker must default to first Markdown")
	}
	m, cmd = jobsTabKey(m, "enter")
	model, _ := m.Update(cmd())
	m = model.(jobsTabModel)
	if strings.ContainsAny(m.detail.text, "\x1b\a") || strings.Contains(m.detail.text, "secret") || !strings.Contains(m.detail.text, "Red") {
		t.Fatal("artifact controls survived")
	}
	before := ansix.Strip(m.View().Content)
	m, _ = jobsTabKey(m, "down")
	if ansix.Strip(m.View().Content) == before {
		t.Fatal("viewer did not scroll")
	}
	jobsTestOK(t, os.Remove(path))
	msg := m.detailRead(false, 1)().(jobsDetailRead)
	if !strings.Contains(msg.text, "File unavailable:") {
		t.Fatal(msg.text)
	}
}
func jobsDetailStateFixture(t *testing.T) (jobsTabModel, *localJobsRunner, string) {
	t.Helper()
	m, _, d := jobsTabFixture(t)
	d.Job.State = true
	jobsTestOK(t, m.act.Save(m.rows[0].Repo, d.Job, d.Coordination))
	a := m.act.(*localJobsActions)
	r := newLocalJobsRunner(t.TempDir(), a.store)
	a.runner = r
	m = jobsTabLoad(t, m, m.load())
	m, c := jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	dir := filepath.Join(r.stateDir(m.jobID), "current")
	for _, owner := range []string{"agent", "human"} {
		jobsTestOK(t, os.MkdirAll(filepath.Join(dir, owner), 0700))
	}
	return m, r, dir
}
func TestJobsTabUIDetailFeedback(t *testing.T) {
	m, _, dir := jobsDetailStateFixture(t)
	agent := filepath.Join(dir, "agent", "notes")
	jobsTestOK(t, os.WriteFile(agent, []byte("unchanged"), 0600))
	m.detail.items = []string{"ITEM-42 Example"}
	m, _ = jobsTabKey(m, "f")
	m, _ = jobsTabKey(m, "enter")
	m, _ = jobsTabKey(m, "needs sources")
	m, c := jobsTabKey(m, "enter")
	msg := c().(jobsTabActionDone)
	jobsTestOK(t, msg.err)
	b, err := os.ReadFile(filepath.Join(dir, "human", "feedback.jsonl"))
	jobsTestOK(t, err)
	if strings.Count(string(b), "\n") != 1 {
		t.Fatalf("not one JSON line: %q", b)
	}
	var feedback struct {
		Item, Note string
		At         time.Time
	}
	jobsTestOK(t, json.Unmarshal(b, &feedback))
	if feedback.Item != "ITEM-42" || feedback.Note != "needs sources" || feedback.At.IsZero() {
		t.Fatalf("%+v", feedback)
	}
	if jobsStateRead(t, agent) != "unchanged" {
		t.Fatal("agent changed")
	}
	m.rows[0].Def.Job.State = false
	m.detail.mode = ""
	m, _ = jobsTabKey(m, "f")
	if m.detail.mode != "" || strings.Contains(ansix.Strip(m.View().Content), "f feedback") {
		t.Fatal("feedback exposed without state")
	}
}
func TestJobsTabUIDetailMemory(t *testing.T) {
	m, _, dir := jobsDetailStateFixture(t)
	path := filepath.Join(dir, "agent", "large.txt")
	data := strings.Repeat("x", jobsDetailFileLimit+50)
	jobsTestOK(t, os.WriteFile(path, []byte(data), 0600))
	outside := filepath.Join(t.TempDir(), "secret")
	jobsTestOK(t, os.WriteFile(outside, []byte("private"), 0600))
	jobsTestOK(t, os.Symlink(outside, filepath.Join(dir, "agent", "link")))
	m.detail = m.loadJobDetail(nil)
	if len(m.detail.files) != 1 {
		t.Fatalf("files: %+v", m.detail.files)
	}
	m, _ = jobsTabKey(m, "m")
	jobsTabContains(t, m, "read-only", "agent/large.txt")
	m, c := jobsTabKey(m, "enter")
	model, _ := m.Update(c())
	m = model.(jobsTabModel)
	if !strings.Contains(m.detail.text, "Truncated: showing at most 256 KiB.") || strings.Count(m.detail.text, "x") != jobsDetailFileLimit {
		t.Fatal("missing bound")
	}
	if jobsStateRead(t, path) != data {
		t.Fatal("viewer modified file")
	}
	if got := jobsDetailReadFile(dir, "agent/link"); strings.Contains(got, "private") {
		t.Fatal("symlink escaped memory root")
	}
}
func TestJobsTabUIDetailNavigation(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	m, c := jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	if m.screen != 3 {
		t.Fatal("idle job did not open detail")
	}
	m, c = jobsTabKey(m, "e")
	if m.modal != "form" || c == nil {
		t.Fatal("detail edit unavailable")
	}
}

func TestJobsTabUIDetailHeadings(t *testing.T) {
	text := "### [item-alpha] Example ###\n```md\n### ignored\n```\n" + strings.Repeat("filler\n", 50000) + "### ITEM-99 Last\n#### ignored\n"
	path := filepath.Join(t.TempDir(), "brief.md")
	jobsTestOK(t, os.WriteFile(path, []byte(text), 0600))
	items := jobsDetailHeadings(jobsDetailReadArtifact(path))
	if len(items) != 2 || jobsDetailItemID(items[0]) != "item-alpha" || jobsDetailItemID(items[1]) != "ITEM-99" {
		t.Fatalf("headings: %#v", items)
	}
}
func TestJobsTabUIDetailHistoryPages(t *testing.T) {
	m := jobsDetailFixture(t)
	m = m.sized(120, 38)
	for i := 0; i < 12; i++ {
		r := m.runs[0]
		r.ID = fmt.Sprintf("older-%d", i)
		r.Result = &jobs.Result{Summary: r.ID}
		m.runs = append(m.runs, r)
	}
	for i := 0; i < 6; i++ {
		m, _ = jobsTabKey(m, "down")
	}
	jobsTabContains(t, m, "Page 2/3", "older-5")
	m, c := jobsTabKey(m, "enter")
	if c == nil || m.runID != "older-5" || m.backScreen != 3 {
		t.Fatal("did not open selected history run")
	}
}
func TestJobsTabUIDetailDraftRefresh(t *testing.T) {
	m := jobsDetailFixture(t)
	m, _ = jobsTabKey(m, "f")
	m, _ = jobsTabKey(m, "enter")
	m, _ = jobsTabKey(m, "q")
	if m.detail.note != "q" {
		t.Fatal("q must be text while entering feedback")
	}
	model, _ := m.Update(jobsTabLoaded{generation: m.generation})
	m = model.(jobsTabModel)
	if m.detail.mode != "note" || m.detail.note != "q" {
		t.Fatal("refresh replaced feedback draft")
	}
}

func TestJobsTabUIDetailScrollBounds(t *testing.T) {
	m := jobsDetailFixture(t)
	m = m.sized(80, 24)
	for i := 0; i < 20; i++ {
		m, _ = jobsTabKey(m, "pgdown")
	}
	bottom := ansix.Strip(m.View().Content)
	m, _ = jobsTabKey(m, "pgup")
	if ansix.Strip(m.View().Content) == bottom {
		t.Fatal("page scroll accumulated beyond bottom")
	}
}
