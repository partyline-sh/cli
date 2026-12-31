package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func TestJobsActivityShortSecretWholeWord(t *testing.T) {
	line, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": "abc abcdef xabc abc. xlongsecretx"}})
	entries, _ := jobs.ParseActivity("codex", line, time.Now(), "abc", "longsecret")
	want := "[redacted] abcdef xabc [redacted]. x[redacted]x"
	if len(entries) != 1 || entries[0].Text != want {
		t.Fatalf("got %+v, want %q", entries, want)
	}
}

func TestJobsActivitySecretsByName(t *testing.T) {
	got := jobsActivitySecrets([]string{"LANG=C", "SHLVL=1", "API_KEY=abc", "EMPTY_SECRET=", "CLAUDE_CODE_SESSION_ATTENDED=1"}, []string{"gh_token=t0k", "PTLN_JOB_TOKEN=run-token"})
	if want := []string{"abc", "t0k", "run-token"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestJobsOverviewNarrowSelectedDetail(t *testing.T) {
	m := jobsOverviewFixture()
	m = m.sized(80, 24)
	base := m.rows[0]
	m.rows = nil
	for i := 0; i < 25; i++ {
		row := base
		row.Def.Job.Name = fmt.Sprintf("job%02d", i)
		row.Def.Job.Description = fmt.Sprintf("Detail for job%02d", i)
		row.Active, row.Last, row.History, row.Activity = nil, nil, nil, nil
		m.rows = append(m.rows, row)
	}
	m.sel = 12
	if view := ansix.Strip(m.View().Content); !strings.Contains(view, "job12") || !strings.Contains(view, "Detail for job12") {
		t.Fatalf("one-column overview hides the selected detail:\n%s", view)
	}
}

// The live read must not turn an in-flight part into "uncertain" or write the record.
func TestJobsSnapshotIsReadOnly(t *testing.T) {
	home := t.TempDir()
	r := newLocalJobsRunner(home, jobs.Store{Root: filepath.Join(home, "runs")})
	run := jobs.Run{ID: "snap", JobID: "local:/repo#news", State: jobs.Running, Started: time.Now(), Notify: &jobs.Delivery{Status: "pending", Parts: []jobs.DeliveryPart{{Status: "sending"}}}}
	jobsTestOK(t, r.store.Save(run))
	dir := r.store.Dir(run.JobID, run.ID)
	jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "supervisor.json"), jobsSupervisor{PID: os.Getpid()}))
	before, err := os.ReadFile(filepath.Join(dir, "run.json"))
	jobsTestOK(t, err)
	got, err := r.snapshotForJob(run.JobID, run.ID)
	jobsTestOK(t, err)
	if got.Notify.Parts[0].Status != "sending" || got.State != jobs.Unknown {
		t.Fatalf("snapshot: %+v", got)
	}
	after, err := os.ReadFile(filepath.Join(dir, "run.json"))
	jobsTestOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("the live snapshot wrote the run record")
	}
}
