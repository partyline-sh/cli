package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/cluster"
	"partyline.sh/partyline/internal/jobs"
)

func TestClusterScheduledJobAndDelivery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newJobsRunnerFixture(t, jobsRunnerSuccess)
	for _, args := range [][]string{{"remote", "add", "origin", "https://example.invalid/team/fixture.git"}, {"branch", "-M", "main"}} {
		out, err := exec.Command("git", append([]string{"-C", f.repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	now := time.Now().UTC()
	spec := fmt.Sprintf("coordination:\n  mode: coordinated\n  remote: origin\n  ref: main\n  tz: UTC\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n    capabilities: [write-worktree, network]\n    on:\n      schedule: '%d %d * * *'\n    notify: [slack]\n", now.Minute(), now.Hour())
	jobsTestOK(t, os.MkdirAll(filepath.Join(f.repo, ".partyline"), 0700))
	jobsTestWrite(t, jobsYAMLPath(f.repo), spec)
	coordinator := clusterNode{home: t.TempDir()}
	coordinator.dir = filepath.Join(coordinator.home, ".partyline", "cluster")
	worker := clusterNode{home: f.home, dir: filepath.Join(f.home, ".partyline", "cluster"), runner: f.r}
	ctx := context.Background()
	var output bytes.Buffer
	jobsTestOK(t, coordinator.cli(ctx, []string{"init"}, strings.NewReader(""), &output))
	db, err := coordinator.database()
	jobsTestOK(t, err)
	defer db.Close()
	server := httptest.NewServer(coordinator.protocol(db))
	defer server.Close()
	inv, err := db.Invite(now)
	jobsTestOK(t, err)
	jobsTestOK(t, worker.cli(ctx, []string{"pair", server.URL, "test worker"}, strings.NewReader(inv.Invitation), &output))
	c, err := worker.worker()
	jobsTestOK(t, err)
	id := cluster.Fingerprint(c.Token)
	if strings.Contains(output.String(), c.Token) {
		t.Fatal("worker credential printed")
	}
	jobsTestOK(t, db.Action(id, "approve", id))
	for _, n := range []clusterNode{coordinator, worker} {
		a := n.jobsActions()
		_, err := a.RegisterRepo(f.repo)
		jobsTestOK(t, err)
		rows, err := a.Rows()
		jobsTestOK(t, err)
		if len(rows) != 1 {
			t.Fatal(rows)
		}
		jobsTestOK(t, a.Approve(rows[0].Def))
		if _, err := a.runner.Start(ctx, rows[0].Def, jobs.StartOptions{}); !errors.Is(err, jobs.ErrUnsupported) {
			t.Fatal("coordinated job started without assignment", err)
		}
	}
	prev := freeGB
	freeGB = func(string) (float64, error) { return 42, nil }
	t.Cleanup(func() { freeGB = prev })
	jobsTestOK(t, coordinator.schedule(db, now))
	jobsTestOK(t, coordinator.schedule(db, now))
	jobsTestOK(t, worker.workerTick(ctx, c))
	var j clusterJournal
	jobsTestOK(t, readJobsJSON(filepath.Join(worker.dir, "assignment.json"), &j))
	if j.RunID == "" || j.Receipt != nil {
		t.Fatalf("missing run intent: %+v", j)
	}
	run := jobsRunnerWait(t, f.r, j.RunID)
	if run.State != jobs.Succeeded || run.Notify == nil || run.Notify.Status != "pending" {
		t.Fatalf("pending offline delivery: %+v", run)
	}
	// No credential is installed during detached execution. Delivery uses a
	// function double after the worker receives another authenticated response.
	unreachable := c
	unreachable.URL = "http://127.0.0.1:0"
	if worker.workerTick(ctx, unreachable) == nil {
		t.Fatal("offline poll succeeded")
	}
	sent := 0
	f.r.notifyPoster = func(context.Context, string, string) (int, error) { sent++; return 200, nil }
	webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestWrite(t, webhook, notifyTestURL)
	jobsTestOK(t, worker.workerTick(ctx, c))
	jobsTestOK(t, worker.workerTick(ctx, c))
	tasks, err := db.Tasks()
	jobsTestOK(t, err)
	if len(tasks) != 1 || tasks[0].State != "succeeded" || sent != 1 {
		t.Fatal("coordinated outcome", tasks, sent)
	}
	r, err := f.r.store.Get(run.JobID, j.RunID)
	jobsTestOK(t, err)
	if r.Notify.Status != "delivered" {
		t.Fatal("missing delivered receipt", r.Notify)
	}
	// Simulate loss of the final acknowledgement. The journal must replay the
	// outcome without invoking the engine or destination a second time.
	jobsTestOK(t, writeJobsJSON(filepath.Join(worker.dir, "assignment.json"), j))
	jobsTestOK(t, worker.workerTick(ctx, c))
	if sent != 1 {
		t.Fatal("duplicate delivery")
	}
	u, err := db.Usage()
	jobsTestOK(t, err)
	if len(u) != 1 || u[0].Runs != 1 || u[0].Missing != 1 {
		t.Fatal("usage replay", u)
	}
}
func TestClusterTransportRestrictions(t *testing.T) {
	for _, origin := range []string{"http://example.com", "http://localhost:8000", "https://user:pw@example.com/", "file:///tmp", "https://example.com/?token=x"} {
		if _, err := clusterURL(origin); err == nil {
			t.Fatal(origin)
		}
	}
	requests := 0
	to := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
	defer to.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to.URL, http.StatusTemporaryRedirect)
	}))
	defer from.Close()
	if clusterCall(context.Background(), clusterConfig{URL: from.URL, Token: "secret"}, "/poll", struct{}{}, nil) == nil || requests != 0 {
		t.Fatal("worker followed redirect")
	}
}

func TestClusterLinuxContainerMounts(t *testing.T) {
	fixture := os.Getenv("PTLN_TEST_CLUSTER_IMAGE")
	image := "fixture@sha256:" + strings.Repeat("a", 64)
	if fixture != "" {
		image = fixture
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	work := filepath.Join(dir, "work")
	result := filepath.Join(dir, "result")
	config := filepath.Join(dir, "client")
	for _, d := range []string{work, result, config, filepath.Join(dir, "codex-home")} {
		jobsTestOK(t, os.Mkdir(d, 0700))
	}
	jobsTestWrite(t, filepath.Join(work, ".git"), "private worktree pointer fixture")
	jobsTestWrite(t, filepath.Join(dir, "worker.json"), "fixture-only")
	jobsTestWrite(t, filepath.Join(work, "input"), "allowed")
	jobsTestWrite(t, filepath.Join(dir, "gitfile"), "gitdir: /run/partyline/git\n")
	jobsTestOK(t, os.Mkdir(filepath.Join(dir, "snapshot.git"), 0700))
	ptln := filepath.Join(dir, "ptln")
	jobsTestWrite(t, ptln, "fixture")
	input := filepath.Join(work, ".job-state")
	jobsTestOK(t, os.Mkdir(input, 0700))
	jobsTestWrite(t, filepath.Join(input, "ledger"), "prior")
	fake := filepath.Join(dir, "codex")
	jobsTestWrite(t, fake, "#!/bin/sh\nset -eu\ntest \"$(cat .job-state/ledger)\" = prior\nif (echo changed > .job-state/ledger) 2>/dev/null; then exit 33; fi\ntest \"$(id -u)\" != 0\ntest -f input\ntest ! -e "+filepath.Join(dir, "worker.json")+"\ntest ! -e /var/run/docker.sock\ntest -z \"\u0024{AWS_SECRET_ACCESS_KEY:-}\"\nprintf '%s\\n' \"$PTLN_JOB_TOKEN\" > \"$PTLN_JOB_RESULT_DIR/token\"\n")
	jobsTestOK(t, os.Chmod(fake, 0755))
	l := jobsLaunch{Worktree: work, Engine: "codex", Args: []string{"codex", "exec", "--dangerously-bypass-approvals-and-sandbox"}, Deadline: time.Now().Add(time.Minute), ClusterImage: image}
	run := jobs.Run{ClusterTask: "fixture", ResultDir: result}
	args, err := clusterContainerArgs(config, dir, run, l, 501, 20, ptln)
	jobsTestOK(t, err)
	all := strings.Join(args, " ")
	for _, v := range []string{"--read-only", "--pull=never", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user 501:20", "--network=bridge", "--entrypoint=/usr/bin/timeout", "--kill-after=5s", "target=" + filepath.Join(work, ".git") + ",readonly"} {
		if !strings.Contains(all, v) {
			t.Fatalf("missing %s", v)
		}
	}
	if _, err := clusterContainerArgs(config, dir, run, l, 0, 0, ptln); err == nil {
		t.Fatal("root engine accepted")
	}
	l.State = true
	if _, err := clusterContainerArgs(config, dir, run, l, 501, 20, ptln); err == nil {
		t.Fatal("remote worker accepted stateful assignment")
	}
	l.CoordinatorLocal = true
	run.ClusterTask = ""
	localArgs, err := clusterContainerArgs(config, dir, run, l, 501, 20, ptln)
	jobsTestOK(t, err)
	if !strings.Contains(strings.Join(localArgs, " "), "target="+input+",readonly") {
		t.Fatal("state input writable")
	}
	if fixture == "" {
		return
	}
	// Exercise the same image contract against a locally cached Linux image
	// with a fixture standing in for Codex. This execution needs no network.
	args, err = clusterContainerArgs(config, dir, run, l, os.Getuid(), os.Getgid(), ptln)
	jobsTestOK(t, err)
	for i, arg := range args {
		if arg == "--network=bridge" {
			args[i] = "--network=none"
		}
		if arg == "--entrypoint=/usr/bin/timeout" {
			args = slices.Insert(args, i, "--mount", "type=bind,source="+fake+",target=/usr/local/bin/codex,readonly")
			break
		}
	}
	docker, err := dockerBinary()
	jobsTestOK(t, err)
	env, err := clusterDockerEnv(docker)
	jobsTestOK(t, err)
	cmd := exec.CommandContext(t.Context(), docker, args...)
	cmd.Env = append(env, "PTLN_JOB_RESULT_DIR="+result, "PTLN_JOB_TOKEN=fixture")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("container fixture: %s %v", output, err)
	}
	b, err := os.ReadFile(filepath.Join(result, "token"))
	jobsTestOK(t, err)
	if string(b) != "fixture\n" {
		t.Fatal("fixture result missing")
	}
}

func TestClusterDepthOneGitSnapshot(t *testing.T) {
	repo := jobsTestRepo(t)
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("-C", repo, "add", ".")
	commit := func() {
		git("-C", repo, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-m", "fixture")
	}
	commit()
	jobsTestWrite(t, filepath.Join(repo, "prompt.md"), "second snapshot")
	git("-C", repo, "add", ".")
	commit()
	git("-C", repo, "remote", "add", "origin", "https://example.invalid/private/foo.git")
	head := git("-C", repo, "rev-parse", "HEAD")
	jobsTestOK(t, clusterGitSnapshot(t.Context(), dir, repo, head))
	local := "--git-dir=" + filepath.Join(dir, "snapshot.git")
	if git(local, "rev-list", "--count", "HEAD") != "1" || git(local, "show", "HEAD:prompt.md") != "second snapshot" || git(local, "remote") != "" || git(local, "rev-parse", "HEAD") != head {
		t.Fatal("snapshot retained history, config or wrong revision")
	}
}
func TestClusterRefusesAmbiguousDelivery(t *testing.T) {
	for _, tc := range []struct {
		status, part string
		held         bool
	}{{"pending", "sending", true}, {"pending", "sent", true}, {"partial", "failed", false}, {"uncertain", "uncertain", true}} {
		t.Run(tc.status+tc.part, func(t *testing.T) {
			r, run, messages := notifyFixture(t, "")
			n := clusterNode{home: r.home, dir: filepath.Join(r.home, ".partyline", "cluster"), runner: r}
			slot := time.Now().UTC().Truncate(time.Minute)
			task := cluster.Task{ID: cluster.TaskID(run.JobID, slot), Spec: cluster.Spec{Job: run.JobID, Definition: "fixture"}, Slot: slot, Attempt: 1}
			run.ClusterTask = task.ID
			run.Slot = jobsSlot(slot)
			run.DefinitionHash = task.Definition
			run.Notify.Status = tc.status
			run.Notify.Parts = []jobs.DeliveryPart{{Status: tc.part}}
			jobsTestOK(t, r.store.Save(run))
			receipt, err := n.observe(clusterJournal{Task: task, RunID: run.ID})
			if tc.held {
				if !errors.Is(err, errClusterUncertain) || receipt != nil {
					t.Fatal("ambiguous outcome released", receipt, err)
				}
			} else if err != nil || receipt.Result.Delivery != "partial" {
				t.Fatal(receipt, err)
			}
			_ = r.deliverNotification(t.Context(), run.ID, false)
			if len(*messages) != 0 {
				t.Fatal("repeated side effect")
			}
		})
	}
}
func TestClusterEnrollmentRetryAndRoles(t *testing.T) {
	node := func() clusterNode {
		h := t.TempDir()
		return clusterNode{home: h, dir: filepath.Join(h, ".partyline", "cluster")}
	}
	coord, worker := node(), node()
	ctx := t.Context()
	var out bytes.Buffer
	jobsTestOK(t, coord.cli(ctx, []string{"init"}, strings.NewReader(""), &out))
	db, err := coord.database()
	jobsTestOK(t, err)
	defer db.Close()
	mux := coord.protocol(db)
	lost := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lost {
			record := httptest.NewRecorder()
			mux.ServeHTTP(record, r)
			if record.Code == 200 {
				http.Error(w, "ack lost", 503)
				lost = false
				return
			}
			w.WriteHeader(record.Code)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	args := []string{"pair", srv.URL, "worker"}
	if coord.cli(ctx, args, strings.NewReader(""), &out) == nil {
		t.Fatal("coordinator paired to another host")
	}
	if worker.cli(ctx, args, strings.NewReader(strings.Repeat("1", 64)), &out) == nil {
		t.Fatal("invalid invitation accepted")
	}
	if role, _ := worker.role(); role != "standalone" {
		t.Fatal("bad invite made a worker")
	}
	inv, err := db.Invite(time.Now())
	jobsTestOK(t, err)
	if worker.cli(ctx, args, strings.NewReader(inv.Invitation), &out) == nil {
		t.Fatal("first response should be lost")
	}
	jobsTestOK(t, worker.cli(ctx, args, strings.NewReader(inv.Invitation), &out))
	m, err := db.Machines(time.Now())
	jobsTestOK(t, err)
	if len(m) != 1 || m[0].State != "pending" {
		t.Fatal("duplicate enrollment", m)
	}
}

func TestClusterIndexRedactsAndSurvivesReindex(t *testing.T) {
	key := "/Users/private-project/secret/fixture.jsonl"
	ix := &usageIndex{Sources: map[string]*usageSource{key: {ID: 7, Gen: 4}}}
	row := usageRow{Source: 7, Gen: 4, usageKey: usageKey{Day: "2026-12-12", Offset: "+00:00", Engine: "codex", Kind: "job", Model: "/Users/private-project/model", Session: "private-session", Folder: "/Users/private-project"}, usageTokens: usageTokens{Input: 2, CacheRead: 6}}
	lines := clusterIndexLines(ix, []usageRow{row}, "worker-origin")
	var out clusterUsageOutbox
	out.stage(lines)
	if out.Sequence != 1 {
		t.Fatal(out)
	}
	exported, err := json.Marshal(out)
	jobsTestOK(t, err)
	for _, s := range []string{"private-", "/Users", "fixture.jsonl"} {
		if bytes.Contains(exported, []byte(s)) {
			t.Fatalf("leaked field %s", s)
		}
	}
	ix.Sources[key].ID = 88
	ix.Sources[key].Gen = 1
	row.Source, row.Gen = 88, 1
	out.stage(clusterIndexLines(ix, []usageRow{row}, "worker-origin"))
	if out.Sequence != 1 {
		t.Fatal("reindex created new origin", out)
	}
	ix.Sources[key].Tied = "job"
	out.stage(clusterIndexLines(ix, []usageRow{row}, "worker-origin"))
	if out.Sequence != 2 {
		t.Fatal("no tombstone")
	}
}

func TestClusterLinuxRefusesADeclaredBoundaryBeforeContainerSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := jobsTestRepo(t)
	elsewhere := realDir(t, t.TempDir(), "secure")
	declareBoundaries(t, open(elsewhere))
	run := jobs.Run{JobID: "example.invalid/project#fixture", ClusterTask: "fixture"}
	_, err := clusterIsolateLinux(t.TempDir(), t.TempDir(), run, jobsLaunch{Engine: "codex", Repo: repo}, nil, io.Discard)
	var refusal *boundaryRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("expected an explicit boundary refusal before Docker or auth access, got %v", err)
	}
}
