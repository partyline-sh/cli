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
	jobsSlackChannel    = regexp.MustCompile(`^[CGD][A-Z0-9]{8,12}$`)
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

// jobsSlackBot returns the bot token and channel. ok is false when no token file exists, so the
// webhook remains the transport; a token without a valid channel is an error, never a fallback.
func jobsSlackBot(home string) (token, channel string, ok bool, err error) {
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
	channel, missing, err = jobsReadNotifyFile(home, "slack-channel", 64)
	if err != nil {
		return "", "", false, err
	}
	if missing || !jobsSlackChannel.MatchString(channel) {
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

// jobsNotificationPlan is the delivery plan. Without a summary artifact it is the existing
// sequence of top-level messages.
func jobsNotificationPlan(run jobs.Run, dir string) ([]jobsSlackMessage, error) {
	summaryPath := ""
	if run.State == jobs.Succeeded {
		summaryPath = jobsArtifactNamed(run, jobsSummaryName)
	}
	if summaryPath == "" {
		texts, err := jobsNotificationMessages(run, dir)
		plan := make([]jobsSlackMessage, len(texts))
		for i, t := range texts {
			plan[i] = jobsSlackMessage{Text: t}
		}
		return plan, err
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
	if strings.TrimSpace(summary) == "" {
		return nil, errors.New("artifact rejected: briefing summary is empty")
	}
	below, err := read(jobsArtifactNamed(run, jobsBelowCutoffName))
	if err != nil {
		return nil, err
	}
	articles, err := read(jobsArtifactNamed(run, jobsBriefingName))
	if err != nil {
		return nil, err
	}
	name := run.JobID[strings.LastIndex(run.JobID, "#")+1:]
	head := name + " — " + run.Ended.Format("2006-01-02") + "\n" + strings.TrimRight(summary, "\n")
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
