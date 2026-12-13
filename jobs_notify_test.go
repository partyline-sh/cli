package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"partyline.sh/partyline/internal/jobs"
)

const notifyTestURL = "https://hooks.slack.com/services/TEST/SECRET"

func notifyFixture(t *testing.T, content string) (*localJobsRunner, jobs.Run, *[]string) {
	t.Helper()
	home := t.TempDir()
	r := newLocalJobsRunner(home, jobs.Store{Root: filepath.Join(home, "runs")})
	r.notifyWait = func(context.Context) error { return nil }
	run := jobs.Run{ID: "notify-run", JobID: "repo#news", State: jobs.Succeeded, Started: time.Now(), Ended: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC), Result: &jobs.Result{Status: jobs.Succeeded, Summary: "updates"}, Notify: &jobs.Delivery{Status: "pending"}}
	jobsTestOK(t, r.store.Prepare(&run))
	dir := r.store.Dir(run.JobID, run.ID)
	jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "supervisor.json"), jobsSupervisor{}))
	if content != "" {
		worktree := t.TempDir()
		jobsTestOK(t, os.MkdirAll(filepath.Join(worktree, "briefing-output"), 0700))
		jobsTestWrite(t, filepath.Join(worktree, "briefing-output", "briefing.md"), content)
		res := *run.Result
		res.Artifacts = []string{"briefing-output/briefing.md"}
		jobsTestOK(t, copyJobsArtifacts(worktree, dir, &res))
		run.Result = &res
	}
	jobsTestOK(t, r.store.Save(run))
	webhook := filepath.Join(home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestWrite(t, webhook, " \n"+notifyTestURL+"\n")
	jobsTestOK(t, os.Chmod(webhook, 0600))
	messages := new([]string)
	r.notifyPoster = func(ctx context.Context, url, text string) (int, error) {
		if url != notifyTestURL {
			t.Fatalf("unexpected webhook")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			t.Error("missing POST deadline")
		}
		// Before POST the durable raw record must contain sending.
		b, err := os.ReadFile(filepath.Join(dir, "run.json"))
		jobsTestOK(t, err)
		var persisted jobs.Run
		jobsTestOK(t, json.Unmarshal(b, &persisted))
		if persisted.Notify.Parts[len(*messages)].Status != "sending" {
			t.Fatal("POST before durable sending")
		}
		*messages = append(*messages, text)
		return 200, nil
	}
	return r, run, messages
}
func notifyDeliver(t *testing.T, r *localJobsRunner, run jobs.Run) jobs.Run {
	t.Helper()
	jobsTestOK(t, r.deliverNotification(context.Background(), run.ID, false))
	result, err := r.store.Get(run.JobID, run.ID)
	jobsTestOK(t, err)
	if result.State != run.State || result.Reason != run.Reason {
		t.Fatal("delivery changed run state/reason")
	}
	return result
}
func TestJobsNotifyParse(t *testing.T) {
	base := "coordination:\n  mode: local-only\n  tz: UTC\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n"
	f, err := jobs.Parse([]byte(base))
	jobsTestOK(t, err)
	d, err := jobs.NewDefinition("repo", f, "news", []byte("prompt"))
	jobsTestOK(t, err)
	// Recreate the exact pre-notify serialization by removing only the additive field.
	b, err := json.Marshal(d)
	jobsTestOK(t, err)
	if strings.Contains(string(b), "notify") {
		t.Fatal("absent notify changed serialization")
	}
	type oldJob struct {
		Name         string            `json:"name"`
		Engine       string            `json:"engine"`
		Prompt       string            `json:"prompt"`
		Capabilities []jobs.Capability `json:"capabilities,omitempty"`
		Limit        jobs.Limit        `json:"limit"`
		On           jobs.Trigger      `json:"on"`
		Catchup      string            `json:"catchup,omitempty"`
	}
	old := struct {
		Repo         string            `json:"repo"`
		Coordination jobs.Coordination `json:"coordination"`
		Job          oldJob            `json:"job"`
		Prompt       string            `json:"prompt_sha256"`
	}{d.RepoID, d.Coordination, oldJob{Name: d.Job.Name, Engine: d.Job.Engine, Prompt: d.Job.Prompt, Limit: d.Job.Limit, On: d.Job.On}, d.PromptSHA256}
	oldBytes, err := json.Marshal(old)
	jobsTestOK(t, err)
	if d.Hash() != fmt.Sprintf("%x", sha256.Sum256(oldBytes)) {
		t.Fatal("old hash changed")
	}
	f, err = jobs.Parse([]byte(base + "    notify: [slack]\n"))
	jobsTestOK(t, err)
	n, err := jobs.NewDefinition("repo", f, "news", []byte("prompt"))
	jobsTestOK(t, err)
	if n.Hash() == d.Hash() {
		t.Fatal("notify did not change hash")
	}
	for _, bad := range []string{"    notify: [email]\n", "    notifications: [slack]\n", "    notify: slack\n"} {
		if _, err := jobs.Parse([]byte(base + bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
func TestJobsNotifySucceededBriefing(t *testing.T) {
	r, run, messages := notifyFixture(t, "# Report\n### First\n**bold** [title](https://example.com)\n"+strings.Repeat("a", 1900)+"\n### Second\n"+strings.Repeat("b", 1900))
	result := notifyDeliver(t, r, run)
	if len(*messages) != 2 || !strings.HasPrefix((*messages)[0], "(1/2) news — 2026-11-28") || !strings.HasPrefix((*messages)[1], "(2/2)") {
		t.Fatalf("parts: %v", *messages)
	}
	if !strings.Contains((*messages)[0], "*Report*\n*First*\n*bold* <https://example.com|title>") || !strings.Contains((*messages)[1], "*Second*") {
		t.Fatal("mrkdwn conversion")
	}
	if result.Notify.Status != "delivered" || len(result.Notify.Parts) != 2 {
		t.Fatalf("%+v", result.Notify)
	}
	for _, p := range result.Notify.Parts {
		if p.Status != "sent" || p.Code != 200 || p.Updated.IsZero() {
			t.Fatal(p)
		}
	}
	notifyDeliver(t, r, result)
	if len(*messages) != 2 {
		t.Fatal("automatic duplicate")
	}
}
func TestJobsNotifyQuiet(t *testing.T) {
	r, run, m := notifyFixture(t, "")
	run.Result.Summary = "no material developments"
	jobsTestOK(t, r.store.Save(run))
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "skipped" || len(*m) != 0 {
		t.Fatal(got.Notify)
	}
}
func TestJobsNotifyFailedRun(t *testing.T) {
	for _, state := range []jobs.State{jobs.Failed, jobs.TimedOut, jobs.Stopped, jobs.Unknown, jobs.Missed} {
		t.Run(string(state), func(t *testing.T) {
			r, run, m := notifyFixture(t, "")
			run.State = state
			run.Reason = "deadline\nexceeded"
			run.Accepted = true
			jobsTestOK(t, r.store.Save(run))
			got := notifyDeliver(t, r, run)
			if state == jobs.Failed || state == jobs.TimedOut {
				if len(*m) != 1 || !strings.Contains((*m)[0], string(state)) || !strings.Contains((*m)[0], "deadline exceeded") || !strings.Contains((*m)[0], run.ID) || strings.Contains((*m)[0], "\n") {
					t.Fatal(*m)
				}
			} else if got.Notify.Status != "skipped" || len(*m) != 0 {
				t.Fatal(got.Notify)
			}
		})
	}
}
func TestJobsNotifyCrashUncertain(t *testing.T) {
	r, run, m := notifyFixture(t, "")
	run.Notify.Parts = []jobs.DeliveryPart{{Status: "sent", Code: 200}, {Status: "sending"}, {}}
	jobsTestOK(t, r.store.Save(run))
	loaded, err := r.store.Get(run.JobID, run.ID)
	jobsTestOK(t, err)
	if loaded.Notify.Status != "uncertain" || loaded.Notify.Parts[1].Status != "uncertain" {
		t.Fatal(loaded.Notify)
	}
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "uncertain" || len(*m) != 0 {
		t.Fatal(got.Notify)
	}
}
func TestJobsNotifyPartial(t *testing.T) {
	r, run, _ := notifyFixture(t, strings.Repeat("### Item\n"+strings.Repeat("a", 2300)+"\n", 3))
	calls := 0
	r.notifyPoster = func(context.Context, string, string) (int, error) {
		calls++
		if calls == 2 {
			return 500, nil
		}
		return 200, nil
	}
	got := notifyDeliver(t, r, run)
	if calls != 2 || got.Notify.Status != "partial" || got.Notify.Parts[1].Code != 500 || got.Notify.Parts[2].Status != "pending" {
		t.Fatal(calls, got.Notify)
	}
}
func TestJobsNotifyBadWebhook(t *testing.T) {
	for _, kind := range []string{"missing", "mode", "url", "empty", "symlink", "poster error"} {
		t.Run(kind, func(t *testing.T) {
			r, run, m := notifyFixture(t, "")
			path := filepath.Join(r.home, ".partyline", "notify", "slack-webhook")
			switch kind {
			case "missing":
				jobsTestOK(t, os.Remove(path))
			case "mode":
				jobsTestOK(t, os.Chmod(path, 0644))
			case "url":
				jobsTestWrite(t, path, "https://example.com/SECRET")
			case "empty":
				jobsTestWrite(t, path, " \n")
			case "symlink":
				jobsTestOK(t, os.Remove(path))
				jobsTestOK(t, os.Symlink("elsewhere", path))
			case "poster error":
				r.notifyPoster = func(context.Context, string, string) (int, error) { return 0, errors.New(notifyTestURL) }
			}
			got := notifyDeliver(t, r, run)
			if got.Notify.Status != "failed" || len(*m) != 0 {
				t.Fatal(got.Notify)
			}
			b, err := os.ReadFile(filepath.Join(r.store.Dir(run.JobID, run.ID), "run.json"))
			jobsTestOK(t, err)
			if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), notifyTestURL) {
				t.Fatal("webhook leaked")
			}
		})
	}
}
func TestJobsNotifyArtifactRejected(t *testing.T) {
	for _, kind := range []string{"symlink", "large", "utf8", "outside", "directory"} {
		t.Run(kind, func(t *testing.T) {
			r, run, m := notifyFixture(t, "valid")
			path := run.Result.Artifacts[0]
			switch kind {
			case "symlink":
				jobsTestOK(t, os.Remove(path))
				target := filepath.Join(t.TempDir(), "target")
				jobsTestWrite(t, target, "secret")
				jobsTestOK(t, os.Symlink(target, path))
			case "large":
				jobsTestWrite(t, path, strings.Repeat("a", 64*1024+1))
			case "utf8":
				jobsTestWrite(t, path, "\xff")
			case "outside":
				path = filepath.Join(t.TempDir(), "000-briefing.md")
				jobsTestWrite(t, path, "secret")
				run.Result.Artifacts[0] = path
			case "directory":
				jobsTestOK(t, os.Remove(path))
				jobsTestOK(t, os.Mkdir(path, 0700))
			}
			jobsTestOK(t, r.store.Save(run))
			got := notifyDeliver(t, r, run)
			if got.Notify.Status != "failed" || !strings.HasPrefix(got.Notify.Reason, "artifact rejected:") || len(*m) != 0 {
				t.Fatal(got.Notify)
			}
		})
	}
}
func TestJobsNotifyManualResend(t *testing.T) {
	r, run, m := notifyFixture(t, "")
	got := notifyDeliver(t, r, run)
	var out bytes.Buffer
	c := jobsCLI{actions: newJobsActions(r.home, r.store, r), out: &out, in: strings.NewReader("no\n")}
	if err := c.run([]string{"notify", run.ID}); err == nil {
		t.Fatal("missing confirmation")
	}
	if len(*m) != 1 || !strings.Contains(out.String(), "may duplicate") {
		t.Fatal("confirmation behavior")
	}
	// Replace fixture's pre-POST index assertion for a new complete attempt.
	r.notifyPoster = func(context.Context, string, string) (int, error) { *m = append(*m, "resent"); return 201, nil }
	jobsTestOK(t, c.run([]string{"notify", run.ID, "--yes"}))
	got, err := r.Get(run.ID)
	jobsTestOK(t, err)
	if len(*m) != 2 || got.Notify.Status != "delivered" || got.Notify.Parts[0].Code != 201 {
		t.Fatal(got.Notify)
	}
}
func TestJobsNotifyDoneArtifact(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	c := jobsCLI{out: &out, getenv: func(k string) string {
		if k == "PTLN_JOB_TOKEN" {
			return "token"
		}
		return dir
	}}
	jobsTestOK(t, c.done([]string{"--status", "succeeded", "--summary", "done", "--artifact", "briefing.md", "--artifact", "output/report.txt"}))
	var res jobs.Result
	jobsTestOK(t, readJobsJSON(filepath.Join(dir, "result.json"), &res))
	if strings.Join(res.Artifacts, ",") != "briefing.md,output/report.txt" {
		t.Fatal(res)
	}
	for _, path := range []string{"../briefing.md", "/tmp/briefing.md"} {
		if c.done([]string{"--status", "succeeded", "--summary", "done", "--artifact", path}) == nil {
			t.Fatal("accepted escape")
		}
	}
}
func TestJobsNotifyFullRefused(t *testing.T) {
	_, err := jobs.Parse([]byte("coordination: {mode: local-only, tz: UTC}\njobs:\n  news: {engine: codex, prompt: prompt.md, capabilities: [full], notify: [slack]}\n"))
	if err == nil || !strings.Contains(err.Error(), "unsandboxed jobs could read") {
		t.Fatal(err)
	}
}
func TestJobsNotifySplitPreservesText(t *testing.T) {
	for _, s := range []string{strings.Repeat("🦊", 9000), strings.Repeat("para\n\n", 3000), "intro\n### One\n" + strings.Repeat("line\n", 4000), strings.Repeat("intro", 3000) + "\n### One\nend"} {
		parts := jobsSplitText(s, 3480)
		if strings.Join(parts, "") != s {
			t.Fatal("text dropped")
		}
		for _, p := range parts {
			if utf8.RuneCountInString(p) > 3480 || !utf8.ValidString(p) {
				t.Fatal("invalid part")
			}
		}
	}
}
func TestJobsNotifyNotInEngine(t *testing.T) {
	f := newJobsRunnerFixture(t, "env\n"+jobsRunnerSuccess)
	webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestWrite(t, webhook, notifyTestURL)
	jobsTestOK(t, os.Chmod(webhook, 0644)) // Reject before POST: the integration test stays offline.
	f.d.Job.Notify = []string{"slack"}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	// The real detached supervisor rejects the mode without touching the network.
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	final := jobsRunnerWait(t, f.r, run.ID)
	deadline := time.Now().Add(3 * time.Second)
	for final.Notify.Status == "pending" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		final, err = f.r.Get(run.ID)
		jobsTestOK(t, err)
	}
	if final.State != jobs.Succeeded || final.Notify.Status != "failed" {
		t.Fatal(final)
	}
	log, err := os.ReadFile(final.LogPath)
	jobsTestOK(t, err)
	if strings.Contains(string(log), notifyTestURL) || strings.Contains(string(log), webhook) {
		t.Fatal("webhook exposed in engine environment/log")
	}
	var launch jobsLaunch
	jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "launch.json"), &launch))
	for _, value := range append(launch.Args, launch.Env...) {
		if strings.Contains(value, "slack-webhook") || strings.Contains(value, notifyTestURL) {
			t.Fatal("webhook exposed to engine")
		}
	}
}

func TestJobsNotifyBriefingLongItems(t *testing.T) {
	content := "# Report\n" + strings.Repeat("opening paragraph\n\n", 400) + "### Large\n" + strings.Repeat("**bold** [title](https://example.com) 🦊\n", 500) + "### Last\nlast item\n"
	parts := jobsBriefingParts(content)
	var recovered strings.Builder
	for i, p := range parts {
		prefix := fmt.Sprintf("(%d/%d) ", i+1, len(parts))
		if !strings.HasPrefix(p, prefix) || utf8.RuneCountInString(p) >= 3500 {
			t.Fatal("invalid part", i, len(p))
		}
		recovered.WriteString(strings.TrimPrefix(p, prefix))
	}
	if recovered.String() != jobsMrkdwn(content) {
		t.Fatal("content was dropped or converted after splitting")
	}
}

func TestJobsNotifyConcurrentDelivery(t *testing.T) {
	r, run, _ := notifyFixture(t, "")
	started, release := make(chan struct{}), make(chan struct{})
	calls := 0
	r.notifyPoster = func(context.Context, string, string) (int, error) {
		calls++
		close(started)
		<-release
		return 200, nil
	}
	done := make(chan error, 2)
	go func() { done <- r.deliverNotification(context.Background(), run.ID, false) }()
	<-started
	go func() { done <- r.deliverNotification(context.Background(), run.ID, false) }()
	close(release)
	jobsTestOK(t, <-done)
	jobsTestOK(t, <-done)
	if calls != 1 {
		t.Fatal("duplicate delivery", calls)
	}
}

func TestJobsNotifyForm(t *testing.T) {
	f := jobsTabForm{values: [12]string{"repo", "news", "prompt.md", "hourly", "codex", "read-repo", "local-only", "UTC", "slack"}}
	j, _, err := f.definition()
	jobsTestOK(t, err)
	if strings.Join(j.Notify, ",") != "slack" {
		t.Fatal("notify missing from form definition")
	}
	f.values[8] = ""
	j, _, err = f.definition()
	jobsTestOK(t, err)
	if len(j.Notify) != 0 {
		t.Fatal("notify not removed")
	}
}

func TestJobsNotifySummaryAndOldRun(t *testing.T) {
	r, run, m := notifyFixture(t, "")
	got := notifyDeliver(t, r, run)
	if len(*m) != 1 || (*m)[0] != "news: updates" || got.Notify.Status != "delivered" {
		t.Fatal(*m, got.Notify)
	}
	run.Notify = nil
	jobsTestOK(t, r.store.Save(run))
	got = notifyDeliver(t, r, run)
	if got.Notify != nil || got.DeliveryLabel() != "no delivery" || len(*m) != 1 {
		t.Fatal("old run gained delivery")
	}
}

func TestJobsNotifySupervisorLaunchFailure(t *testing.T) {
	f := newJobsRunnerFixture(t, jobsRunnerSuccess)
	f.d.Job.Notify = []string{"slack"}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	f.r.supervisorExecutable = filepath.Join(f.home, "missing-supervisor")
	webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestWrite(t, webhook, notifyTestURL)
	jobsTestOK(t, os.Chmod(webhook, 0600))
	calls := 0
	f.r.notifyPoster = func(_ context.Context, _ string, message string) (int, error) {
		calls++
		if !strings.Contains(message, "failed") {
			t.Fatal(message)
		}
		return 200, nil
	}
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	if err == nil || run.State != jobs.Failed || run.Notify.Status != "delivered" || calls != 1 {
		t.Fatal(run, err, calls)
	}
}
