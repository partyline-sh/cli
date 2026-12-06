package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"gopkg.in/yaml.v3"
	"partyline.sh/partyline/internal/clispec"
	"partyline.sh/partyline/internal/jobs"
)

const jobsFieldsYAML = "coordination:\n  mode: local-only\n  tz: America/Vancouver\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n    on:\n      schedule: 0 7 * * *\n"

func jobsFieldsDefinition(t *testing.T, model, description string) jobs.Definition {
	t.Helper()
	f, err := jobs.Parse([]byte(jobsFieldsYAML))
	jobsTestOK(t, err)
	j := f.Jobs["news"]
	j.Model, j.Description = model, description
	f.Jobs["news"] = j
	b, err := yaml.Marshal(f)
	jobsTestOK(t, err)
	f, err = jobs.Parse(b)
	jobsTestOK(t, err)
	d, err := jobs.NewDefinition("example.com/team/repo", f, "news", []byte("first prompt"))
	jobsTestOK(t, err)
	return d
}

func TestJobsFieldsOldHash(t *testing.T) {
	// Computed by running HEAD's pre-change internal/jobs/jobs.go on jobsFieldsYAML.
	d := jobsFieldsDefinition(t, "", "")
	const oldHash = "2e6bb14741984f7945178dedcff4c9d33cc93ad508de005b1c34503f3c3bd99d"
	if d.Hash() != oldHash {
		t.Fatalf("old hash changed: %s", d.Hash())
	}
	a := &fileJobsApprovals{path: filepath.Join(t.TempDir(), "approved.json")}
	jobsTestOK(t, a.change(d.ID(), oldHash))
	if !a.Approved(d) {
		t.Fatal("old approval lost")
	}
}

func TestJobsFieldsModel(t *testing.T) {
	base := jobsFieldsDefinition(t, "", "")
	model := "future model;$(echo unsafe)"
	d := jobsFieldsDefinition(t, "  "+model+"  ", "")
	if d.Job.Model != model || d.Hash() == base.Hash() {
		t.Fatal("model not trimmed or hashed")
	}
	for _, engine := range []string{"codex", "claude"} {
		d.Job.Engine, d.Job.Capabilities = engine, []jobs.Capability{jobs.CapFull}
		cmd, err := jobsEngineCommand(d, "/tmp/results")
		jobsTestOK(t, err)
		flag := "-m"
		if engine == "claude" {
			flag = "--model"
		}
		found := false
		for i := range cmd.Args {
			if cmd.Args[i] == flag && i+1 < len(cmd.Args) && cmd.Args[i+1] == model {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s argv: %#v", engine, cmd.Args)
		}
		d.Job.Model = ""
		cmd, err = jobsEngineCommand(d)
		jobsTestOK(t, err)
		for _, arg := range cmd.Args {
			if arg == flag {
				t.Fatalf("blank model passed: %#v", cmd.Args)
			}
		}
		d.Job.Model = model
	}
	for _, model := range []string{"-bad", "  -bad", "bad\x00", "bad\n", "\tmodel", "bad\u0085"} {
		input := jobsFieldsYAML + fmt.Sprintf("    model: %q\n", model)
		if _, err := jobs.Parse([]byte(input)); err == nil {
			t.Fatalf("accepted model %q", model)
		}
	}
}

func TestJobsFieldsDescription(t *testing.T) {
	d := jobsFieldsDefinition(t, "", "")
	a := &fileJobsApprovals{path: filepath.Join(t.TempDir(), "approved.json")}
	jobsTestOK(t, a.Approve(d))
	changed := jobsFieldsDefinition(t, "", "  A daily report  ")
	if changed.Job.Description != "A daily report" || changed.Hash() != d.Hash() || !a.Approved(changed) {
		t.Fatal("description changed approval or was not trimmed")
	}
	changed = jobsFieldsDefinition(t, "other", "A daily report")
	if a.Approved(changed) {
		t.Fatal("model change retained approval")
	}
	jobsFieldsDefinition(t, "", strings.Repeat("界", 200))
	for _, desc := range []string{strings.Repeat("界", 201), "two\nlines", "two\rlines", "two\u2028lines"} {
		if _, err := jobs.Parse([]byte(jobsFieldsYAML + fmt.Sprintf("    description: %q\n", desc))); err == nil {
			t.Fatalf("accepted description %q", desc)
		}
	}
}

func TestJobsFieldsShowJob(t *testing.T) {
	home, repo := t.TempDir(), jobsTestRepo(t)
	store := jobs.Store{Root: t.TempDir()}
	approvals := &fileJobsApprovals{path: filepath.Join(home, ".partyline", "jobs", "approved.json")}
	runner := &storeRunner{FakeRunner: &jobs.FakeRunner{Approvals: approvals}, store: store}
	a := newJobsActions(home, store, runner)
	j := jobsTestJob("news")
	j.Description = "Daily report"
	jobsTestOK(t, a.Save(repo, j, jobs.Coordination{Mode: jobs.ModeLocalOnly, TZ: "America/Vancouver"}))
	row := jobsTestRows(t, a)[0]
	jobsTestOK(t, a.Approve(row.Def))
	run, err := runner.Start(context.Background(), row.Def, jobs.StartOptions{})
	jobsTestOK(t, err)
	var out bytes.Buffer
	c := jobsCLI{actions: a, out: &out}
	before := time.Now()
	jobsTestOK(t, c.run([]string{"show", "news"}))
	for _, want := range []string{"Job: " + row.Def.ID(), "Description: Daily report", "Engine: codex", "Model: default", "Schedule: 0 7 * * * (America/Vancouver)", "Approved here: true", "Last run: " + run.ID} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, &out)
		}
	}
	next := before
	for i := 0; i < 3; i++ {
		next = nextJobsRun(j.On.Schedule, "America/Vancouver", next)
		if !strings.Contains(out.String(), jobsTime(next)) {
			t.Fatalf("missing next run %s: %s", next, &out)
		}
	}
	out.Reset()
	jobsTestOK(t, c.run([]string{"show", run.ID}))
	wantRun := fmt.Sprintf("Run: %s\nJob: %s\nState: running\nStarted: %s\nEnded: -\nReason: \nOutput log: \nAccepted: false\nDelivery: no delivery\nKnown remaining processes (observations may be incomplete):\n", run.ID, run.JobID, jobsTime(run.Started))
	if out.String() != wantRun {
		t.Fatalf("run show changed:\n%s", &out)
	}
	j.Model = "future"
	jobsTestOK(t, a.Save(repo, j, row.Def.Coordination))
	out.Reset()
	jobsTestOK(t, c.run([]string{"show", row.Def.ID()}))
	if !strings.Contains(out.String(), "Model: future") {
		t.Fatal(out.String())
	}
}

func TestJobsFieldsRegistry(t *testing.T) {
	spec, _ := clispec.Lookup("jobs")
	var out bytes.Buffer
	clispec.PrintHelp(&out, spec)
	for _, want := range []string{"show <job-or-run>", "description, model"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help missing %s", want)
		}
	}
}

func TestJobsFieldsForm(t *testing.T) {
	repo, home := jobsTestRepo(t), t.TempDir()
	a := newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil)
	var out bytes.Buffer
	c := jobsCLI{actions: a, repo: repo, in: strings.NewReader("news\nprompt.md\nhourly\nclaude\nfull\nlocal-only\nUTC\n\nfalse\n  Daily report  \n  future model  \n"), out: &out, getenv: os.Getenv}
	jobsTestOK(t, c.run([]string{"add"}))
	row := jobsTestRows(t, a)[0]
	if row.Def.Job.Description != "Daily report" || row.Def.Job.Model != "future model" {
		t.Fatalf("add lost fields: %+v", row.Def.Job)
	}
	m := newJobsTabModel(a)
	m.rows = []jobRow{row}
	opened := m.openForm(true)().(jobsTabFormOpened)
	jobsTestOK(t, opened.err)
	if opened.form.values[10] != "Daily report" || opened.form.values[11] != "future model" {
		t.Fatal("edit did not populate fields")
	}
	m.form = opened.form
	m.modal = "form"
	m.form.field = 10
	m.form.values[10], m.form.values[11] = "Edited report", "another model"
	m.formKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.form.field != 11 {
		t.Fatal("model not reachable")
	}
	m.formKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.form.field != 0 {
		t.Fatal("form does not wrap")
	}
	j, coord, err := m.form.definition()
	jobsTestOK(t, err)
	jobsTestOK(t, a.Save(repo, j, coord))
	row = jobsTestRows(t, a)[0]
	if row.Def.Job.Description != "Edited report" || row.Def.Job.Model != "another model" {
		t.Fatal("form lost fields")
	}
}
