package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

// Persisted pairing state is the sole authority. Both flags default false for
// old phones; discovery and the outbox are untouched until delivery is opted in.
func watchMailbox(ctx context.Context) {
	var discovery mailboxSourceSchedule
	o := newRemoteOutbox()
	defer o.Close()
	// Whatever was queued before access was chosen per session, or while this was not running,
	// and is not included now is removed before anything is collected or sealed.
	_, _ = o.Revoke()
	ticker := time.NewTicker(watcherTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			_ = withMailboxCollectLock(func() error {
				phones, err := remotePhones()
				if err != nil {
					return err
				}
				var recipients []mailbox.Recipient
				for _, p := range phones {
					recipients = append(recipients, mailbox.Recipient{Route: p.ID, Mailbox: p.Mailbox, Enabled: p.DeliveryEnabled})
				}
				// Errors contain no source text. Keep retrying the unadvanced cursor.
				return collectMailboxTickWithOutbox(now, recipients, discovery.sources, o)
			})
		}
	}
}

func collectMailboxTick(now time.Time, phones []mailbox.Recipient) error {
	return collectMailboxTickWithDiscovery(now, phones, discoverMailboxSources)
}

func collectMailboxTickWithDiscovery(now time.Time, phones []mailbox.Recipient, discover func(time.Time) []mailboxSource) error {
	o := newRemoteOutbox()
	defer o.Close()
	return collectMailboxTickWithOutbox(now, phones, discover, o)
}

func collectMailboxTickWithOutbox(now time.Time, phones []mailbox.Recipient, discover func(time.Time) []mailboxSource, o *mailbox.Outbox) error {
	enabled := false
	for _, p := range phones {
		enabled = enabled || p.Mailbox && p.Enabled
	}
	if !enabled {
		return nil
	}
	settings, err := loadSettings()
	if err != nil {
		return err
	}
	// Only conversations the person turned on for the phone are collected. The list is read on
	// every tick, so turning one off stops its collection from the next tick.
	included := map[string]bool{}
	for _, id := range settings.RemoteIncluded {
		included[id] = true
	}
	// A source whose identity could not be read is passed on: nothing is read from it, and its
	// failure is reported and retried as before.
	blocked := func(s mailboxSource) bool { return !s.DiscoveryFailed && !included[s.ID] }
	sources := discover(now)
	var active []string
	for _, s := range sources {
		if !blocked(s) {
			active = append(active, s.Path)
		}
	}
	if err := o.CollectPruneErrors(active); err != nil {
		return err
	}
	budget := int64(mailboxCollectBudget)
	var failures []error
	since := loadRemoteAccessSince()
	for _, s := range sources {
		if blocked(s) {
			continue
		}
		if !s.DiscoveryFailed {
			if err := remoteMailboxSince(o, s, since); err != nil {
				failures = append(failures, errors.New("mailbox: source needs retry"))
				continue
			}
		}
		ready, err := o.CollectReady(s.Path, now)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !ready {
			continue
		}
		used, err := collectMailboxSource(o, s, phones, now, budget)
		// Store only a failure marker: parser errors may include source text.
		if e := o.CollectAttempt(s.Path, now, err != nil); e != nil {
			failures = append(failures, e)
		}
		if err != nil {
			failures = append(failures, errors.New("mailbox: source needs retry"))
		}
		budget -= used
		if budget <= 0 {
			break
		}
	}
	return errors.Join(failures...)
}

// Discovery reads only metadata, without the UI inventory's title cache (which
// is not an approved plaintext message store). Nested Claude subagent files are
// outside this glob; Codex's native session metadata identifies spawned agents.
func discoverMailboxSources(now time.Time) []mailboxSource {
	var sources []mailboxSource
	probed := map[string]bool{}
	add := func(path, engine, id string) {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(now.Add(-30*24*time.Hour)) {
			return
		}
		sources = append(sources, mailboxSource{Path: path, Engine: engine, ID: id, Modified: info.ModTime()})
	}
	add(chatLogPath(), "chat", "chat")
	for _, root := range loadSessionRoots() {
		files, _ := filepath.Glob(filepath.Join(root.Home, ".claude", "projects", "*", "*.jsonl"))
		for _, path := range files {
			if strings.HasPrefix(filepath.Base(path), "agent-") {
				continue
			}
			add(path, "claude", "claude:"+strings.TrimSuffix(filepath.Base(path), ".jsonl"))
		}
		_ = filepath.WalkDir(filepath.Join(root.Home, ".codex", "sessions"), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(now.Add(-30*24*time.Hour)) {
				return nil
			}
			probed[path] = true
			id, probeErr := mailboxCodexProbe(path, info)
			if probeErr != nil {
				sources = append(sources, mailboxSource{Path: path, Engine: "codex", Modified: info.ModTime(), DiscoveryFailed: true})
				return nil
			}
			if id == "" {
				return nil
			}
			add(path, "codex", "codex:"+id)
			return nil
		})
	}
	mailboxDiscovery.Lock()
	for path := range mailboxDiscovery.files {
		if !probed[path] {
			delete(mailboxDiscovery.files, path)
		}
	}
	mailboxDiscovery.Unlock()
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].Modified.Equal(sources[j].Modified) {
			return sources[i].Path < sources[j].Path
		}
		return sources[i].Modified.Before(sources[j].Modified)
	})
	return sources
}
