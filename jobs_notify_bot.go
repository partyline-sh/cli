package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// A briefing that ships a summary posts it as one parent message, the below-cutoff list as
// replies in its thread, then each article as its own message. Thread replies need the Slack
// bot (chat.postMessage); an incoming webhook cannot thread, so that plan fails closed.
type jobsSlackMessage struct {
	Text   string
	Thread bool
}

var (
	jobsSummaryName     = regexp.MustCompile(`^[0-9]{3}-briefing-summary\.md$`)
	jobsBelowCutoffName = regexp.MustCompile(`^[0-9]{3}-briefing-below-cutoff\.md$`)
	jobsBotToken        = regexp.MustCompile(`^xoxb-[A-Za-z0-9-]{10,200}$`)
	jobsSlackTS         = regexp.MustCompile(`^[0-9]{6,12}\.[0-9]{1,9}$`)
)

// The bot seam receives the token only in the supervisor. It returns the HTTP status, the
// message ts Slack assigned (for threading) and an error whose text never includes the token.
type jobsSlackBotPoster func(ctx context.Context, token, channel, text, threadTS string) (int, string, error)

func jobsPostSlackBot(ctx context.Context, token, channel, text, threadTS string) (int, string, error) {
	payload := map[string]any{"channel": channel, "text": text, "unfurl_links": false, "unfurl_media": false}
	if threadTS != "" {
		payload["thread_ts"] = threadTS
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://slack.com/api/chat.postMessage", bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+token)
	// A redirect must not forward the token or payload to another host.
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", errors.New("request failed")
	}
	defer res.Body.Close()
	var out struct {
		OK    bool   `json:"ok"`
		TS    string `json:"ts"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&out); err != nil {
		return res.StatusCode, "", errors.New("unreadable Slack response")
	}
	if !out.OK {
		// Slack's error codes (not_in_channel, invalid_auth, ...) carry no secrets.
		code := out.Error
		if !regexp.MustCompile(`^[a-z_]{1,64}$`).MatchString(code) {
			code = "unknown_error"
		}
		return res.StatusCode, "", errors.New("Slack error: " + code)
	}
	return res.StatusCode, out.TS, nil
}

// jobsReadNotifyFile reads a supervisor-owned notification setting: a regular file, mode 600,
// never followed through a symlink. missing reports that the file does not exist at all.
func jobsReadNotifyFile(home, name string, limit int64) (value string, missing bool, err error) {
	path := filepath.Join(home, ".partyline", "notify", name)
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", true, nil
		}
		return "", false, fmt.Errorf("%s file unavailable", name)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s must be a regular file", name)
	}
	if info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return "", false, fmt.Errorf("%s file must have mode 600", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return "", false, fmt.Errorf("%s file unreadable or too large", name)
	}
	return strings.TrimSpace(string(b)), false, nil
}

// jobsSlackBot returns the bot token and channel: the job's own channel when it names one,
// otherwise the machine default file. ok is false when no token file exists, so the webhook
// remains the transport; a token without a valid channel is an error, never a fallback.
func jobsSlackBot(home, jobChannel string) (token, channel string, ok bool, err error) {
	token, missing, err := jobsReadNotifyFile(home, "slack-bot-token", 512)
	if err != nil {
		return "", "", false, err
	}
	if missing {
		return "", "", false, nil
	}
	if !jobsBotToken.MatchString(token) {
		return "", "", false, errors.New("slack-bot-token must be a Slack bot token (xoxb-)")
	}
	if jobChannel != "" {
		if !jobs.SlackChannelID.MatchString(jobChannel) {
			return "", "", false, errors.New("job slack_channel is not a Slack channel ID")
		}
		return token, jobChannel, true, nil
	}
	channel, missing, err = jobsReadNotifyFile(home, "slack-channel", 64)
	if err != nil {
		return "", "", false, err
	}
	if missing || !jobs.SlackChannelID.MatchString(channel) {
		return "", "", false, errors.New("slack-channel must hold a Slack channel ID")
	}
	return token, channel, true, nil
}

func jobsArtifactNamed(run jobs.Run, re *regexp.Regexp) string {
	if run.Result == nil {
		return ""
	}
	for _, path := range run.Result.Artifacts {
		if re.MatchString(filepath.Base(path)) {
			return path
		}
	}
	return ""
}

func jobsRunStats(run jobs.Run) string {
	if run.Started.IsZero() || run.Ended.IsZero() || !run.Ended.After(run.Started) {
		return ""
	}
	line := "Run: " + run.Ended.Sub(run.Started).Round(time.Second).String() + " total"
	if run.Notify != nil && run.Notify.Engine != "" {
		line = run.Notify.Engine + " · " + line
	}
	for _, p := range run.Phases {
		if p.Name == "engine" && !p.StartedAt.IsZero() && p.EndedAt.After(p.StartedAt) {
			line += " · research " + p.EndedAt.Sub(p.StartedAt).Round(time.Second).String()
		}
	}
	return "_" + line + "_"
}

// jobsSplitPlain bounds one section's text for Slack without numbering it.
func jobsSplitPlain(markdown string) []string {
	var out []string
	for _, part := range jobsSplitText(jobsMrkdwn(markdown), 3499) {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}

func jobsSlackChannelOf(s *jobs.Slack) string {
	if s == nil {
		return ""
	}
	return s.Channel
}

// jobsSlackWhen reports whether a run in this state should notify at all.
func jobsSlackWhen(s *jobs.Slack, state jobs.State) bool {
	when := "both"
	if s != nil && s.When != "" {
		when = s.When
	}
	switch when {
	case "success":
		return state == jobs.Succeeded
	case "failure":
		return state != jobs.Succeeded
	}
	return true
}

// jobsArtifactFile finds the stored artifact for a configured file name; stored names carry an
// NNN- order prefix.
func jobsArtifactFile(run jobs.Run, name string) string {
	if run.Result == nil || name == "" {
		return ""
	}
	for _, path := range run.Result.Artifacts {
		base := filepath.Base(path)
		if base == name || (len(base) > 4 && base[3] == '-' && base[4:] == name && strings.Trim(base[:3], "0123456789") == "") {
			return path
		}
	}
	return ""
}

func jobsSlackLayout(s *jobs.Slack) bool {
	return s != nil && (s.Summary != "" || s.Thread != "" || s.Posts != "")
}

// jobsNotificationPlan is the delivery plan. A job with a slack layout names its own summary,
// thread and posts artifacts. Without one, a run that ships briefing-summary.md keeps the
// earlier briefing layout, and anything else is the existing sequence of top-level messages.
func jobsNotificationPlan(run jobs.Run, dir string, s *jobs.Slack) ([]jobsSlackMessage, error) {
	var summaryPath, threadPath, postsPath string
	switch {
	case run.State != jobs.Succeeded:
	case jobsSlackLayout(s):
		// Every configured file is required: a run that silently dropped one would otherwise post
		// a partial briefing as if it were complete.
		for _, f := range []struct{ role, name string }{{"summary", s.Summary}, {"thread", s.Thread}, {"posts", s.Posts}} {
			if f.name != "" && jobsArtifactFile(run, f.name) == "" {
				return nil, fmt.Errorf("slack.%s artifact %s was not produced by the run", f.role, f.name)
			}
		}
		summaryPath, threadPath, postsPath = jobsArtifactFile(run, s.Summary), jobsArtifactFile(run, s.Thread), jobsArtifactFile(run, s.Posts)
	default:
		if summaryPath = jobsArtifactNamed(run, jobsSummaryName); summaryPath != "" {
			threadPath, postsPath = jobsArtifactNamed(run, jobsBelowCutoffName), jobsArtifactNamed(run, jobsBriefingName)
		}
	}
	if summaryPath == "" && postsPath == "" {
		return jobsTopLevel(jobsNotificationMessages(run, dir))
	}
	read := func(path string) (string, error) {
		if path == "" {
			return "", nil
		}
		content, err := jobsReadBriefing(dir, path)
		if err != nil {
			return "", fmt.Errorf("artifact rejected: %w", err)
		}
		return content, nil
	}
	summary, err := read(summaryPath)
	if err != nil {
		return nil, err
	}
	below, err := read(threadPath)
	if err != nil {
		return nil, err
	}
	articles, err := read(postsPath)
	if err != nil {
		return nil, err
	}
	name := run.JobID[strings.LastIndex(run.JobID, "#")+1:]
	head := name + " — " + run.Ended.Format("2006-01-02")
	if strings.TrimSpace(summary) != "" {
		head += "\n" + strings.TrimRight(summary, "\n")
	} else if run.Result != nil && run.Result.Summary != "" {
		head += "\n" + run.Result.Summary
	}
	if stats := jobsRunStats(run); stats != "" {
		head += "\n\n" + stats
	}
	var plan []jobsSlackMessage
	for i, part := range jobsSplitPlain(head) {
		plan = append(plan, jobsSlackMessage{Text: part, Thread: i > 0})
	}
	if strings.TrimSpace(below) != "" {
		for _, part := range jobsSplitPlain(below) {
			plan = append(plan, jobsSlackMessage{Text: part, Thread: true})
		}
	}
	if strings.TrimSpace(articles) != "" {
		for _, part := range jobsBriefingParts(jobsUIDFooters(articles)) {
			plan = append(plan, jobsSlackMessage{Text: part})
		}
	}
	return plan, nil
}

func jobsTopLevel(texts []string, err error) ([]jobsSlackMessage, error) {
	plan := make([]jobsSlackMessage, len(texts))
	for i, t := range texts {
		plan[i] = jobsSlackMessage{Text: t}
	}
	return plan, err
}

func jobsPlanThreads(plan []jobsSlackMessage) bool {
	for _, m := range plan {
		if m.Thread {
			return true
		}
	}
	return false
}

var jobsUIDHeading = regexp.MustCompile(`^(#{2,3}) ([A-Za-z0-9_-]{6,80}) · (.+)$`)

// jobsUIDFooters moves each article's leading UID from its heading to a small footer line, so
// the post opens with the readable title while the UID stays available for feedback.
func jobsUIDFooters(markdown string) string {
	var out strings.Builder
	for _, item := range jobsBriefingItems(markdown) {
		first, rest, _ := strings.Cut(item, "\n")
		m := jobsUIDHeading.FindStringSubmatch(strings.TrimRight(first, "\r"))
		if m == nil {
			out.WriteString(item)
			continue
		}
		body := strings.TrimRight(rest, "\n")
		out.WriteString(m[1] + " " + m[3] + "\n" + body + "\n\n_ref " + m[2] + "_\n\n")
	}
	return out.String()
}
