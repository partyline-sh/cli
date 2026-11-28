package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// The seam receives secrets only in the supervisor. Its errors are never persisted.
type jobsSlackPoster func(context.Context, string, string) (int, error)

func jobsPostSlack(ctx context.Context, webhook, message string) (int, error) {
	body, err := json.Marshal(map[string]string{"text": message})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	// A redirect must not forward the webhook or payload to another host.
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	return res.StatusCode, nil
}

func jobsSlackWebhook(home string) (string, error) {
	f, err := os.OpenFile(filepath.Join(home, ".partyline", "notify", "slack-webhook"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("webhook file unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("webhook must be a regular file")
	}
	if info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return "", errors.New("webhook file must have mode 600")
	}
	b, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(b) > 8192 {
		return "", errors.New("webhook file unreadable or too large")
	}
	value := strings.TrimSpace(string(b))
	if value == "" {
		return "", errors.New("webhook file is empty")
	}
	u, err := url.Parse(value)
	if err != nil || !strings.HasPrefix(value, "https://hooks.slack.com/") || u.Scheme != "https" || u.Host != "hooks.slack.com" || u.User != nil || u.Fragment != "" {
		return "", errors.New("webhook must be an https://hooks.slack.com/ URL")
	}
	return value, nil
}

var jobsBriefingName = regexp.MustCompile(`^[0-9]{3}-briefing\.md$`)
var jobsBold = regexp.MustCompile(`\*\*([^\n]+?)\*\*`)
var jobsLink = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\n]+)\)`)
var jobsHeading = regexp.MustCompile(`(?m)^#{1,6} (.*)$`)

func jobsMrkdwn(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	s = jobsBold.ReplaceAllString(s, "*$1*")
	s = jobsLink.ReplaceAllString(s, "<$2|$1>")
	return jobsHeading.ReplaceAllString(s, "*$1*")
}

// Split hierarchically; retain every byte, including separators. Rune counts bound Slack text.
func jobsSplitText(s string, limit int) []string { return jobsSplitTextAt(s, limit, 0) }
func jobsSplitTextAt(s string, limit, level int) []string {
	if utf8.RuneCountInString(s) <= limit {
		return []string{s}
	}
	for index, separator := range []string{"\n\n", "\n"} {
		if index < level {
			continue
		}
		chunks := strings.SplitAfter(s, separator)
		if len(chunks) == 1 {
			continue
		}

		var out []string
		current := ""
		for _, chunk := range chunks {
			if utf8.RuneCountInString(current)+utf8.RuneCountInString(chunk) <= limit {
				current += chunk
				continue
			}
			if current != "" {
				out = append(out, current)
				current = ""
			}
			if utf8.RuneCountInString(chunk) > limit {
				pieces := jobsSplitTextAt(chunk, limit, index+1)
				out = append(out, pieces[:len(pieces)-1]...)
				current = pieces[len(pieces)-1]
			} else {
				current = chunk
			}
		}
		if current != "" {
			out = append(out, current)
		}
		return out
	}
	r := []rune(s)
	var out []string
	for len(r) > limit {
		out = append(out, string(r[:limit]))
		r = r[limit:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

func jobsReadBriefing(dir, path string) (string, error) {
	// Stored artifacts have a flat, supervisor-owned namespace. Do not trust result paths.
	expected := filepath.Join(dir, "artifacts", filepath.Base(path))
	if path != expected {
		return "", errors.New("outside run artifact store")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", errors.New("artifact store unavailable")
	}
	defer root.Close()
	infoDir, err := root.Lstat("artifacts")
	if err != nil || !infoDir.IsDir() || infoDir.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("artifact store must be a regular directory")
	}
	f, err := root.OpenFile(filepath.Join("artifacts", filepath.Base(path)), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("not a readable regular file (symlinks refused)")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	if info.Size() > 64*1024 {
		return "", errors.New("larger than 64 KiB")
	}
	b, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	if err != nil {
		return "", errors.New("unreadable")
	}
	if len(b) > 64*1024 {
		return "", errors.New("larger than 64 KiB")
	}
	if !utf8.Valid(b) {
		return "", errors.New("invalid UTF-8")
	}
	return string(b), nil
}

func jobsNotificationMessages(run jobs.Run, dir string) ([]string, error) {
	name := run.JobID[strings.LastIndex(run.JobID, "#")+1:]
	switch run.State {
	case jobs.Succeeded:
		if run.Result == nil {
			return []string{name + ": succeeded"}, nil
		}
		if run.Result.Summary == "no material developments" {
			return nil, nil
		}
		for _, path := range run.Result.Artifacts {
			if !jobsBriefingName.MatchString(filepath.Base(path)) {
				continue
			}
			content, err := jobsReadBriefing(dir, path)
			if err != nil {
				return nil, fmt.Errorf("artifact rejected: %w", err)
			}
			header := name + " — " + run.Ended.Format("2006-01-02") + "\n"
			parts := jobsBriefingParts(header + content)
			return parts, nil
		}
		return []string{name + ": " + run.Result.Summary}, nil
	case jobs.Failed, jobs.TimedOut:
		return []string{strings.Join(strings.Fields(fmt.Sprintf("%s: %s: %s (run %s)", name, run.State, run.Reason, run.ID)), " ")}, nil
	default:
		return nil, nil
	}
}

// Hold the record lock through all POSTs. Durable sending precedes each side effect.
func (r *localJobsRunner) deliverNotification(ctx context.Context, id string, manual bool) error {
	found, err := r.lookup(id)
	if err != nil {
		return err
	}
	dir := r.store.Dir(found.JobID, id)
	return withJobsFileLock(filepath.Join(dir, "record.lock"), func() error {
		run, err := r.store.Get(found.JobID, id)
		if err != nil {
			return err
		}
		if !run.State.Terminal() {
			return errors.New("run has not ended")
		}
		if run.Notify == nil {
			if manual {
				return errors.New("run has no notification configured")
			}
			return nil
		}
		if !manual && run.Notify.Status != "pending" {
			return r.store.Save(run)
		}
		run.Notify = &jobs.Delivery{Updated: time.Now()}
		save := func(status, reason string) error {
			run.Notify.Status, run.Notify.Reason, run.Notify.Updated = status, reason, time.Now()
			return r.store.Save(run)
		}
		messages, err := jobsNotificationMessages(run, dir)
		if err != nil {
			return save("failed", err.Error())
		}
		if len(messages) == 0 {
			return save("skipped", "")
		}
		webhook, err := jobsSlackWebhook(r.home)
		if err != nil {
			return save("failed", err.Error())
		}
		run.Notify.Parts = make([]jobs.DeliveryPart, len(messages))
		for i := range run.Notify.Parts {
			run.Notify.Parts[i] = jobs.DeliveryPart{Status: "pending", Updated: time.Now()}
		}
		poster := r.notifyPoster
		if poster == nil {
			poster = jobsPostSlack
		}
		for i, message := range messages {
			part := &run.Notify.Parts[i]
			part.Status, part.Updated = "sending", time.Now()
			if err := save("pending", ""); err != nil {
				return err
			}
			postCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			code, postErr := poster(postCtx, webhook, message)
			cancel()
			part.Code, part.Updated = code, time.Now()
			if postErr != nil || code < 200 || code >= 300 {
				part.Status = "failed"
				part.Reason = "HTTP request failed"
				if postErr == nil {
					part.Reason = fmt.Sprintf("HTTP status %d", code)
				}
				status := "failed"
				if i > 0 {
					status = "partial"
				}
				return save(status, part.Reason)
			}
			part.Status = "sent"
			status := "partial"
			if i == len(messages)-1 {
				status = "delivered"
			}
			if err := save(status, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// Convert whole Markdown items before measuring: links and escaping can expand text.
// Reserve exactly the label width, repeating when a larger part count needs more digits.
func jobsBriefingParts(markdown string) []string {
	if utf8.RuneCountInString(jobsMrkdwn(markdown)) < 3500 {
		return []string{jobsMrkdwn(markdown)}
	}
	starts := regexp.MustCompile(`(?m)^### `).FindAllStringIndex(markdown, -1)
	var items []string
	previous := 0
	for _, start := range starts {
		if start[0] > previous {
			items = append(items, jobsMrkdwn(markdown[previous:start[0]]))
		}
		previous = start[0]
	}
	items = append(items, jobsMrkdwn(markdown[previous:]))
	count := 2
	for {
		width := len(fmt.Sprintf("(%d/%d) ", count, count))
		limit := 3499 - width
		var parts []string
		current := ""
		for _, item := range items {
			if utf8.RuneCountInString(current)+utf8.RuneCountInString(item) <= limit {
				current += item
				continue
			}
			if current != "" {
				parts = append(parts, current)
				current = ""
			}
			pieces := jobsSplitText(item, limit)
			parts = append(parts, pieces[:len(pieces)-1]...)
			current = pieces[len(pieces)-1]
		}
		if current != "" {
			parts = append(parts, current)
		}
		if len(fmt.Sprintf("(%d/%d) ", len(parts), len(parts))) > width {
			count = len(parts)
			continue
		}
		for i := range parts {
			parts[i] = fmt.Sprintf("(%d/%d) %s", i+1, len(parts), parts[i])
		}
		return parts
	}
}
