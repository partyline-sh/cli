package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

func TestClusterBrowserVerificationAndDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, harness, state, delivery string
		sent                           int
	}{
		{"verified", "test -f report.txt\nprintf 'PTLN_BROWSER_VERIFIED\\n'\n", "succeeded", "delivered", 1},
		{"skipped", "printf '1 skipped\\n'\n", "failed", "skipped", 0},
		{"failed", "printf 'PTLN_BROWSER_VERIFIED\\n'\nexit 1\n", "failed", "skipped", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("PARTYLINE_TEST_CHROME", "")
			engine := strings.Replace(jobsRunnerSuccess, "printf 'engine output\\n'", "printf 'PTLN_BROWSER_VERIFIED\\n'", 1)
			f := newJobsRunnerFixture(t, engine)
			now := time.Now().UTC()
			spec := fmt.Sprintf(`coordination:
  mode: coordinated
  remote: origin
  ref: main
  tz: UTC
jobs:
  news:
    engine: codex
    prompt: prompt.md
    capabilities: [write-worktree, network]
    browser: required
    browser-check: browser.sh
    on:
      schedule: '%d %d * * *'
    notify: [slack]
`, now.Minute(), now.Hour())
			jobsTestOK(t, os.MkdirAll(filepath.Join(f.repo, ".partyline"), 0700))
			jobsTestWrite(t, jobsYAMLPath(f.repo), spec)
			jobsTestWrite(t, filepath.Join(f.repo, "browser.sh"), tc.harness)
			for _, args := range [][]string{
				{"remote", "add", "origin", "https://fixture.invalid/team/browser.git"},
				{"branch", "-M", "main"},
				{"add", "."},
				{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "browser job"},
			} {
				if out, err := exec.Command("git", append([]string{"-C", f.repo}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %s", err, out)
				}
			}
			ctx := t.Context()
			coordinator := clusterNode{home: t.TempDir()}
			coordinator.dir = filepath.Join(coordinator.home, ".partyline", "cluster")
			worker := clusterNode{home: f.home, dir: filepath.Join(f.home, ".partyline", "cluster"), runner: f.r}
			var output bytes.Buffer
			jobsTestOK(t, coordinator.cli(ctx, []string{"init"}, strings.NewReader(""), &output))
			db, err := coordinator.database()
			jobsTestOK(t, err)
			defer db.Close()
			server := httptest.NewServer(coordinator.protocol(db))
			defer server.Close()
			inv, err := db.Invite(now)
			jobsTestOK(t, err)
			jobsTestOK(t, worker.cli(ctx, []string{"pair", server.URL, "browser fixture"}, strings.NewReader(inv.Invitation), &output))
			c, err := worker.worker()
			jobsTestOK(t, err)
			id := cluster.Fingerprint(c.Token)
			jobsTestOK(t, db.Action(id, "approve", id))
			for _, n := range []clusterNode{coordinator, worker} {
				a := n.jobsActions()
				_, err := a.RegisterRepo(f.repo)
				jobsTestOK(t, err)
				rows, err := a.Rows()
				jobsTestOK(t, err)
				if len(rows) != 1 || len(rows[0].Problems) != 0 {
					t.Fatalf("job definition: %+v", rows)
				}
				jobsTestOK(t, a.Approve(rows[0].Def))
			}
			prev := freeGB
			freeGB = func(string) (float64, error) { return 42, nil }
			t.Cleanup(func() { freeGB = prev })
			jobsTestOK(t, coordinator.schedule(db, now))
			defs, err := worker.approvedJobs()
			jobsTestOK(t, err)
			eligible, _ := clusterSpecs(defs)
			available := int64(42e9)
			var bye clusterReply
			jobsTestOK(t, clusterCall(ctx, c, "/poll", clusterPoll{Available: &available, Eligible: eligible}, &bye))
			if bye.Task != nil {
				t.Fatalf("worker without a browser probe claimed %+v", bye.Task)
			}
			jobsTestOK(t, worker.workerTick(ctx, c))
			pending, err := db.Pending()
			jobsTestOK(t, err)
			if len(pending) != 1 {
				t.Fatalf("browser job was removed from the queue without a runtime: %+v", pending)
			}

			chrome := filepath.Join(f.home, "fixture-chrome")
			jobsTestWrite(t, chrome, `#!/bin/sh
set -eu
for arg do
  case "$arg" in --screenshot=*) printf 'fixture' > "${arg#*=}";; esac
done
printf '<button>42</button>\n'
`)
			jobsTestOK(t, os.Chmod(chrome, 0700))
			t.Setenv("PARTYLINE_TEST_CHROME", chrome)
			jobsTestOK(t, worker.workerTick(ctx, c))
			var j clusterJournal
			jobsTestOK(t, readJobsJSON(filepath.Join(worker.dir, "assignment.json"), &j))
			if j.RunID == "" {
				t.Fatal("verified browser runtime never received a job")
			}
			run := jobsRunnerWait(t, f.r, j.RunID)
			if string(run.State) != tc.state || !run.BrowserRequired || run.BrowserVerified != (tc.sent == 1) ||
				run.Notify == nil || run.Notify.Status != "pending" {
				log, _ := os.ReadFile(run.LogPath)
				t.Fatalf("run before delivery: %+v, fixture output %s", run, log)
			}
			sent := 0
			f.r.notifyPoster = func(context.Context, string, string) (int, error) { sent++; return 200, nil }
			webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
			jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
			jobsTestWrite(t, webhook, notifyTestURL)
			jobsTestOK(t, worker.workerTick(ctx, c))
			jobsTestOK(t, worker.workerTick(ctx, c))
			saved, err := f.r.store.Get(run.JobID, j.RunID)
			jobsTestOK(t, err)
			tasks, err := db.Tasks()
			jobsTestOK(t, err)
			if saved.Notify.Status != tc.delivery || sent != tc.sent || len(tasks) != 1 || tasks[0].State != tc.state || tasks[0].Delivery != tc.delivery {
				t.Fatalf("delivery %d, run %+v, tasks %+v", sent, saved.Notify, tasks)
			}
			jobsTestWrite(t, filepath.Join(f.repo, "browser.sh"), tc.harness+"# changed\n")
			defs, err = worker.approvedJobs()
			jobsTestOK(t, err)
			if len(defs) != 0 {
				t.Fatal("changing the check script preserved the previous approval")
			}
		})
	}
}
