package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

type clusterLoopFixture struct {
	coordinator, worker clusterNode
	cfg                 clusterConfig
	db                  *cluster.Store
	m                   clusterLoopManifest
	path, repo, owner   string
}

func newClusterLoopFixture(t *testing.T) clusterLoopFixture {
	t.Helper()
	worker, err := localCluster()
	jobsTestOK(t, err)
	co := clusterNode{home: t.TempDir()}
	co.dir = filepath.Join(co.home, ".partyline", "cluster")
	ctx := context.Background()
	jobsTestOK(t, co.cli(ctx, []string{"init"}, nil, io.Discard))
	db, err := co.database()
	jobsTestOK(t, err)
	t.Cleanup(func() { db.Close() })
	server := httptest.NewServer(co.protocol(db))
	t.Cleanup(server.Close)
	inv, err := db.Invite(time.Now())
	jobsTestOK(t, err)
	jobsTestOK(t, worker.cli(ctx, []string{"pair", server.URL, "loop-worker"}, strings.NewReader(inv.Invitation), io.Discard))
	cfg, err := worker.worker()
	jobsTestOK(t, err)
	owner := cluster.Fingerprint(cfg.Token)
	jobsTestOK(t, db.Action(owner, "approve", owner))
	repo, _ := loopRepo(t)
	_, err = gitLoop(repo, "remote", "add", "origin", "https://example.invalid/team/sample.git")
	jobsTestOK(t, err)
	base, err := gitLoop(repo, "rev-parse", "HEAD")
	jobsTestOK(t, err)
	m := clusterLoopManifest{Project: "example.invalid/team/sample", Branch: "test/remote", Base: base, Briefs: []string{stepBrief("One", "ok1.txt")}, Checks: []string{"true"}, Config: loopConfig{Reviewers: [][]string{{"claude"}}, Builder: json.RawMessage(`"claude"`)}}
	path := filepath.Join(t.TempDir(), "manifest.json")
	jobsTestOK(t, writeJobsJSON(path, m))
	return clusterLoopFixture{co, worker, cfg, db, m, path, repo, owner}
}
func (f clusterLoopFixture) queue(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	jobsTestOK(t, f.coordinator.loopCLI([]string{"queue", f.owner, f.path}, &out))
	return strings.TrimSpace(out.String())
}

func TestClusterLoopReservationAndRecovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newClusterLoopFixture(t)
	id := f.queue(t)
	if got := f.queue(t); got != id {
		t.Fatal("reservation retry changed task", got)
	}
	if err := f.db.Action(f.owner, "remove", f.owner); !errors.Is(err, cluster.ErrOwned) {
		t.Fatal("removed reserved worker", err)
	}
	other := f.m
	other.Checks = []string{"false"}
	if _, err := f.db.ReserveLoop(f.owner, other.spec(), time.Now()); !errors.Is(err, cluster.ErrOwned) {
		t.Fatal("branch collision", err)
	}
	ctx := context.Background()
	jobsTestOK(t, f.worker.workerTick(ctx, f.cfg))
	rows, err := f.db.Tasks()
	jobsTestOK(t, err)
	if rows[0].State != "reserved" {
		t.Fatal("unapproved offer accepted", rows)
	}
	jobsTestOK(t, f.worker.loopCLI([]string{"approve", f.repo, f.path}, io.Discard))
	otherToken, err := cluster.Secret()
	jobsTestOK(t, err)
	inv, err := f.db.Invite(time.Now())
	jobsTestOK(t, err)
	jobsTestOK(t, f.db.Enroll(inv.Invitation, otherToken, "other", time.Now()))
	otherWorker := cluster.Fingerprint(otherToken)
	jobsTestOK(t, f.db.Action(otherWorker, "approve", otherWorker))
	claim, err := f.db.Poll(otherWorker, "test", nil, nil, []cluster.Spec{f.m.spec()}, time.Now())
	if err != nil || claim != nil {
		t.Fatal("wrong worker received reservation", claim, err)
	}
	calls := 0
	old := launchClusterLoop
	launchClusterLoop = func(clusterNode, string) error { calls++; return nil }
	t.Cleanup(func() { launchClusterLoop = old })
	jobsTestOK(t, f.worker.workerTick(ctx, f.cfg))
	if calls != 1 {
		t.Fatal("expected exactly one launch", calls)
	}
	if err := f.db.CancelLoop(id); err == nil {
		t.Fatal("cancelled an assigned branch")
	}
	if err := f.worker.workerTick(ctx, f.cfg); !errors.Is(err, errClusterUncertain) {
		t.Fatal("lost launch", err)
	}
	// Replaying the coordinator assignment after losing the local pointer
	// recovers the existing intent without another launch.
	jobsTestOK(t, os.Remove(filepath.Join(f.worker.dir, "assignment.json")))
	jobsTestOK(t, f.worker.workerTick(ctx, f.cfg))
	if calls != 1 {
		t.Fatal("replayed detached launch", calls)
	}
	if !clusterLoopProtected(f.worker.loopCheckout(id)) {
		t.Fatal("uncertain worktree eligible for removal")
	}
	if err := f.worker.reconcile(id, "skipped"); err == nil {
		t.Fatal("job reconciliation released a loop")
	}
	jobsTestOK(t, f.worker.loopCLI([]string{"reconcile", id, "--writers-stopped"}, io.Discard))
	jobsTestOK(t, f.worker.workerTick(ctx, f.cfg))
	rows, err = f.db.Tasks()
	jobsTestOK(t, err)
	if rows[0].State != "stopped" || clusterLoopProtected(f.worker.loopCheckout(id)) {
		t.Fatal(rows)
	}
	jobsTestOK(t, f.worker.loopCLI([]string{"revoke", f.m.spec().Definition}, io.Discard))
	offers, err := f.worker.loopOffers()
	if err != nil || len(offers) != 0 {
		t.Fatal(offers, err)
	}
}

func TestClusterLoopDetachedExecution(t *testing.T) {
	if os.Getenv("PARTYLINE_TMUX_E2E") != "1" {
		t.Skip("set PARTYLINE_TMUX_E2E=1 for isolated provider fixtures")
	}
	requireCheckSandbox(t)
	for _, steps := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d-steps", steps), func(t *testing.T) { testClusterLoopDetached(t, steps) })
	}
}

func testClusterLoopDetached(t *testing.T, steps int) {
	t.Helper()
	tmuxTestServer(t, fmt.Sprintf("ptln-cluster-loop-%d-%d", os.Getpid(), steps))
	t.Setenv("PARTYLINE_CLUSTER_LOOP_FIXTURE", "1")
	bin := t.TempDir()
	jobsTestOK(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0755))
	jobsTestOK(t, os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 91\n"), 0755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := newClusterLoopFixture(t)
	if steps == 2 {
		f.m.Briefs = append(f.m.Briefs, stepBrief("Two", "ok1.txt"))
	}
	jobsTestOK(t, writeJobsJSON(f.path, f.m))
	jobsTestOK(t, f.worker.loopCLI([]string{"approve", f.repo, f.path}, io.Discard))
	id := f.queue(t)
	jobsTestOK(t, f.worker.workerTick(context.Background(), f.cfg))
	dir := f.worker.loopAttempt(id)
	for deadline := time.Now().Add(100 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		// Deliberately leave coordinator and poller idle throughout both steps.
		var s clusterLoopSession
		if readJobsJSON(filepath.Join(dir, "session.json"), &s) != nil || s.Batch == "" {
			continue
		}
		b, err := loadBatch(s.Batch)
		if err != nil || len(b.Ends) != steps || clusterLoopContractorActive(b) {
			continue
		}
		if b.Branch != f.m.Branch || len(b.Runs) != steps || s.PID == os.Getpid() {
			t.Fatal("detached run identity", s, b)
		}
		data, err := os.ReadFile(filepath.Join(s.Checkout, "ok1.txt"))
		if err != nil || string(data) != "built\n" {
			t.Fatal(string(data), err)
		}
		base, err := gitLoop(f.repo, "rev-parse", "HEAD")
		if err != nil || base != f.m.Base {
			t.Fatal("source checkout changed", base, err)
		}
		jobsTestOK(t, f.worker.workerTick(context.Background(), f.cfg))
		rows, err := f.db.Tasks()
		jobsTestOK(t, err)
		if rows[0].State != "succeeded" {
			t.Fatal(rows)
		}
		return
	}
	b, _ := os.ReadFile(filepath.Join(dir, "session.log"))
	var s clusterLoopSession
	_ = readJobsJSON(filepath.Join(dir, "session.json"), &s)
	batch, _ := loadBatch(s.Batch)
	if batch != nil {
		for _, id := range batch.Runs {
			r, _ := loadLoopRun(id)
			t.Logf("step %+v", r)
			logs, _ := filepath.Glob(filepath.Join(loopDir(id), "*.log"))
			for _, p := range logs {
				data, _ := os.ReadFile(p)
				t.Logf("%s: %s", p, data)
			}
		}
	}
	t.Fatalf("detached batch did not finish: %s", b)
}

func TestClusterLoopServicePaths(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PARTYLINE_SERVICE_ROOT", root)
	jobsTestOK(t, clusterServicePath(filepath.Join(root, "work", "not-created")))
	outside := t.TempDir()
	if err := clusterServicePath(filepath.Join(outside, "checkout")); err == nil {
		t.Fatal("accepted external path")
	}
	jobsTestOK(t, os.Symlink(outside, filepath.Join(root, "link")))
	if err := clusterServicePath(filepath.Join(root, "link", "checkout")); err == nil {
		t.Fatal("accepted symlink escape")
	}
}

func TestClusterLoopReviewRejectsManifestRevisions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			briefs := []string{goodBrief}
			if count == 2 {
				briefs = append(briefs, stepBrief("Two", "ok1.txt"))
			}
			who := loopSession{Keys: []string{"cluster:" + strings.Repeat("a", 64)}, Engine: "claude"}
			b, r, err := recordBatch(repo, who, []string{"true"}, "claude", briefs, nil)
			jobsTestOK(t, err)
			jobsTestOK(t, r.set(loopBatchRev, "reviewing", "started", nil))
			applyBatchReview(r, b, []loopReview{{Engine: "claude", Findings: []loopFinding{{Priority: "P1", Claim: "acceptance misses the goal"}}}})
			r, err = loadLoopRun(r.ID)
			jobsTestOK(t, err)
			if r.State != loopFailed || !strings.Contains(r.Note, "corrected manifest") {
				t.Fatal("no recovery instructions", r.State, r.Note)
			}
			if loopEditable(r, 2) {
				t.Fatal("worker assignment was editable")
			}
			if err = batchRevise(r.ID, briefs, nil); err == nil {
				t.Fatal("mutable batch")
			}
			if err = loopReviseBrief(r.ID, goodBrief); err == nil {
				t.Fatal("mutable loop brief")
			}
			if _, err = batchReviseStep(r, goodBrief); err == nil {
				t.Fatal("mutable step brief")
			}
		})
	}
}
