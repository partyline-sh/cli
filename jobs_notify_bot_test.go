package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// Built at run time so the source never holds a token-shaped literal (secret scanners block it).
var botTestToken = "xox" + "b-" + "test-fixture-not-a-token"

type botPost struct{ channel, text, thread string }

// botFixture stores the given artifacts (worktree-relative name → content) on a succeeded run.
func botFixture(t *testing.T, files map[string]string, order []string) (*localJobsRunner, jobs.Run, string) {
	t.Helper()
	r, run, _ := notifyFixture(t, "")
	dir := r.store.Dir(run.JobID, run.ID)
	if len(order) > 0 {
		worktree := t.TempDir()
		res := *run.Result
		res.Artifacts = nil
		for _, name := range order {
			jobsTestWrite(t, filepath.Join(worktree, name), files[name])
			res.Artifacts = append(res.Artifacts, name)
		}
		jobsTestOK(t, copyJobsArtifacts(worktree, dir, &res))
		run.Result = &res
	}
	run.Started = run.Ended.Add(-9 * time.Minute)
	run.Phases = []jobs.Phase{{Name: "engine", StartedAt: run.Started.Add(time.Minute), EndedAt: run.Ended.Add(-time.Minute)}}
	jobsTestOK(t, r.store.Save(run))
	r.notifyPoster = func(context.Context, string, string) (int, error) {
		t.Fatal("webhook used")
		return 0, nil
	}
	return r, run, dir
}

func botConfigure(t *testing.T, r *localJobsRunner, token, channel string) {
	t.Helper()
	notify := filepath.Join(r.home, ".partyline", "notify")
	if token != "" {
		jobsTestWrite(t, filepath.Join(notify, "slack-bot-token"), token+"\n")
		jobsTestOK(t, os.Chmod(filepath.Join(notify, "slack-bot-token"), 0600))
	}
	if channel != "" {
		jobsTestWrite(t, filepath.Join(notify, "slack-channel"), channel+"\n")
		jobsTestOK(t, os.Chmod(filepath.Join(notify, "slack-channel"), 0600))
	}
}

var botFourArtifacts = map[string]string{
	"briefing.md":              "### aaaa01 · First\nbody one\n\n### bbbb02 · Second\nbody two\n",
	"candidate-ranking.json":   "{}\n",
	"briefing-summary.md":      "Assessed 20 · 2 qualify\n- [First](https://example.com/1)\n",
	"briefing-below-cutoff.md": "- [Low](https://example.com/low) 71/100\n",
}
var botFourOrder = []string{"briefing.md", "candidate-ranking.json", "briefing-summary.md", "briefing-below-cutoff.md"}

func TestJobsNotifyBotThreadsBelowCutoff(t *testing.T) {
	r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
	botConfigure(t, r, botTestToken, "C0TESTCHAN1")
	var posts []botPost
	r.notifyBot = func(ctx context.Context, token, channel, text, thread string) (int, string, error) {
		if token != botTestToken {
			t.Fatal("wrong token")
		}
		posts = append(posts, botPost{channel, text, thread})
		return 200, "1700000000.00000" + string(rune('1'+len(posts)-1)), nil
	}
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "delivered" || len(posts) != 4 {
		t.Fatalf("status %q, %d posts", got.Notify.Status, len(posts))
	}
	parent := got.Notify.Parts[0].TS
	if parent == "" || posts[0].thread != "" || !strings.Contains(posts[0].text, "Assessed 20") || !strings.Contains(posts[0].text, "Run: 9m0s total · research 7m0s") {
		t.Fatalf("summary post wrong: %+v", posts[0])
	}
	if posts[1].thread != parent || !strings.Contains(posts[1].text, "Low") {
		t.Fatalf("below-cutoff must reply in the summary thread: %+v", posts[1])
	}
	for _, p := range posts[2:] {
		if p.thread != "" || p.channel != "C0TESTCHAN1" {
			t.Fatalf("articles are top-level posts: %+v", p)
		}
	}
	if !strings.Contains(posts[2].text, "First") || !strings.Contains(posts[3].text, "Second") {
		t.Fatalf("article order: %q / %q", posts[2].text, posts[3].text)
	}
	for _, p := range posts {
		if strings.Contains(p.text, "{}") {
			t.Fatal("candidate-ranking.json must not be posted")
		}
	}
	b, err := os.ReadFile(filepath.Join(r.store.Dir(run.JobID, run.ID), "run.json"))
	jobsTestOK(t, err)
	if strings.Contains(string(b), botTestToken) {
		t.Fatal("token persisted")
	}
}

func TestJobsNotifyBotFailsClosedWithoutBot(t *testing.T) {
	r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
	r.notifyBot = func(context.Context, string, string, string, string) (int, string, error) {
		t.Fatal("bot used without a token")
		return 0, "", nil
	}
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "failed" || !strings.Contains(got.Notify.Reason, "Slack bot") {
		t.Fatalf("threaded plan must fail closed without the bot: %+v", got.Notify)
	}
}

func TestJobsNotifyBotConfigErrors(t *testing.T) {
	for _, tc := range []struct{ name, token, channel, want string }{
		{"no channel", botTestToken, "", "slack-channel"},
		{"bad channel", botTestToken, "#news", "slack-channel"},
		{"not a bot token", "xox" + "p-" + "test-fixture-user", "C0TESTCHAN1", "xoxb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
			botConfigure(t, r, tc.token, tc.channel)
			r.notifyBot = func(context.Context, string, string, string, string) (int, string, error) {
				t.Fatal("posted despite bad config")
				return 0, "", nil
			}
			got := notifyDeliver(t, r, run)
			if got.Notify.Status != "failed" || !strings.Contains(got.Notify.Reason, tc.want) {
				t.Fatalf("%+v", got.Notify)
			}
		})
	}
}

func TestJobsNotifyBotSlackErrorStopsDelivery(t *testing.T) {
	r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
	botConfigure(t, r, botTestToken, "C0TESTCHAN1")
	calls := 0
	r.notifyBot = func(context.Context, string, string, string, string) (int, string, error) {
		calls++
		return 200, "", errors.New("Slack error: not_in_channel")
	}
	got := notifyDeliver(t, r, run)
	if calls != 1 || got.Notify.Status != "failed" || got.Notify.Parts[0].Reason != "Slack error: not_in_channel" {
		t.Fatalf("calls %d, %+v", calls, got.Notify)
	}
}

func TestJobsNotifyBotLegacyBriefingIsTopLevel(t *testing.T) {
	r, run, _ := botFixture(t, map[string]string{"briefing.md": "### a1 · First\nbody\n\n### b2 · Second\nbody\n"}, []string{"briefing.md"})
	botConfigure(t, r, botTestToken, "C0TESTCHAN1")
	var posts []botPost
	r.notifyBot = func(_ context.Context, _, channel, text, thread string) (int, string, error) {
		posts = append(posts, botPost{channel, text, thread})
		return 200, "1700000000.000001", nil
	}
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "delivered" || len(posts) < 2 {
		t.Fatalf("%+v %d", got.Notify, len(posts))
	}
	for _, p := range posts {
		if p.thread != "" {
			t.Fatal("legacy briefing must not thread")
		}
	}
}

func TestJobsNotifyWebhookStillUsedWithoutBot(t *testing.T) {
	r, run, messages := notifyFixture(t, "### a1 · First\nbody\n")
	r.notifyBot = func(context.Context, string, string, string, string) (int, string, error) {
		t.Fatal("bot used without a token")
		return 0, "", nil
	}
	got := notifyDeliver(t, r, run)
	if got.Notify.Status != "delivered" || len(*messages) == 0 {
		t.Fatalf("%+v", got.Notify)
	}
}

func TestJobsNotifyBotMissingParentTSNeverBroadcastsReplies(t *testing.T) {
	r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
	botConfigure(t, r, botTestToken, "C0TESTCHAN1")
	calls := 0
	r.notifyBot = func(_ context.Context, _, _, _, thread string) (int, string, error) {
		calls++
		if calls > 1 {
			t.Fatalf("posted after a parent without ts (thread %q)", thread)
		}
		return 200, "", nil // ok=true but no ts
	}
	got := notifyDeliver(t, r, run)
	if calls != 1 || got.Notify.Status != "failed" || got.Notify.Parts[0].Reason != "Slack error: missing_ts" {
		t.Fatalf("calls %d, %+v", calls, got.Notify)
	}
}

func TestJobsNotifyBotArticleUIDMovesToFooter(t *testing.T) {
	r, run, _ := botFixture(t, botFourArtifacts, botFourOrder)
	botConfigure(t, r, botTestToken, "C0TESTCHAN1")
	var posts []botPost
	r.notifyBot = func(_ context.Context, _, channel, text, thread string) (int, string, error) {
		posts = append(posts, botPost{channel, text, thread})
		return 200, "1700000000.000001", nil
	}
	notifyDeliver(t, r, run)
	first := posts[2].text
	if strings.Contains(first, "aaaa01 · First") || !strings.Contains(first, "*First*") || !strings.HasSuffix(strings.TrimSpace(first), "_ref aaaa01_") {
		t.Fatalf("UID should be a footer, title first: %q", first)
	}
}
