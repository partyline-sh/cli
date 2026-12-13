package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestMailboxCollectDiscoverySchedule(t *testing.T) {
	s, o, now := collectFixture(t)
	var schedule mailboxSourceSchedule
	calls := 0
	discover := func(time.Time) []mailboxSource {
		calls++
		return []mailboxSource{s}
	}
	tick := func(at time.Time) {
		t.Helper()
		err := collectMailboxTickWithDiscovery(at, collectPhones, func(at time.Time) []mailboxSource { return schedule.load(at, discover) })
		if err != nil {
			t.Fatal(err)
		}
	}
	collectWrite(t, s.Path, collectRow("one", now.Format(time.RFC3339Nano), "first"), false)
	tick(now)
	collectWrite(t, s.Path, collectRow("two", now.Format(time.RFC3339Nano), "second"), true)
	tick(now.Add(watcherTick))
	if calls != 1 {
		t.Fatal("discovery repeated between refreshes", calls)
	}
	if n, err := o.Backlog(); err != nil || n != 2 {
		t.Fatal("cached source was not collected", n, err)
	}
	tick(now.Add(time.Minute))
	if calls != 2 {
		t.Fatal("discovery did not refresh", calls)
	}
	// A disabled tick must not discover, including when a refresh is due.
	if err := collectMailboxTickWithDiscovery(now.Add(2*time.Minute), []mailbox.Recipient{{Route: "old", Enabled: true}}, func(time.Time) []mailboxSource { t.Fatal("disabled discovery"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestMailboxCollectMissingTimestampLaterAppend(t *testing.T) {
	s, o, now := collectFixture(t)
	collectWrite(t, s.Path, collectRow("", "", "same"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	later := now.Add(14 * 24 * time.Hour)
	collectWrite(t, s.Path, collectRow("", "", "same"), true)
	collectRun(t, o, s, later, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 2 || got[0].At != now.Format(time.RFC3339Nano) || got[1].At != later.Format(time.RFC3339Nano) {
		t.Fatal("append inherited source clock")
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := mailbox.NewOutbox(relayDir())
	defer reopened.Close()
	// Move both records in a rewrite: the fallback rule permits ambiguous equal
	// no-ID text to match either saved record, but never creates a new clock.
	collectWrite(t, s.Path, "{}\n"+collectRow("", "", "same")+collectRow("", "", "same"), false)
	collectRun(t, reopened, s, later.Add(time.Hour), mailboxCollectBudget)
	if n, err := reopened.Backlog(); err != nil || n != 2 {
		t.Fatal("rewrite changed clocks", n, err)
	}
}

func TestMailboxCollectDiscoveryWindowAndOldestFirst(t *testing.T) {
	_, _, now := collectFixture(t)
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		id  string
		age time.Duration
	}{{"new", time.Hour}, {"old", 29 * 24 * time.Hour}, {"expired", 31 * 24 * time.Hour}} {
		path := filepath.Join(dir, entry.id+".jsonl")
		if err := os.WriteFile(path, []byte(collectRow(entry.id, now.Add(-entry.age).Format(time.RFC3339Nano), entry.id)), 0600); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-entry.age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	sources := discoverMailboxSources(now)
	if len(sources) != 2 || sources[0].ID != "claude:old" || sources[1].ID != "claude:new" {
		t.Fatal("window or discovery order")
	}
	includeDiscoveredMailboxSources(t, now)
	if err := collectMailboxTick(now, collectPhones); err != nil {
		t.Fatal(err)
	}
	got := collectSaved(t)
	if len(got) != 2 || got[0].ID != "old" || got[1].ID != "new" {
		t.Fatal("initial collection order")
	}
}
