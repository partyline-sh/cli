package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMailboxCollectUnsettledHeadAndMissingTimestamp(t *testing.T) {
	s, o, now := collectFixture(t)
	for _, text := range []string{"", `{"uuid":"one"`} {
		collectWrite(t, s.Path, text, false)
		collectRun(t, o, s, now, mailboxCollectBudget)
		raw, err := o.CollectState(s.Path)
		if err != nil || len(raw) != 0 {
			t.Fatal("unsettled identity saved", err)
		}
	}
	row := collectRow("one", "invalid", "message")
	collectWrite(t, s.Path, row, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 1 || got[0].Kind == "gap" || got[0].At != now.Format(time.RFC3339Nano) {
		t.Fatal("timestamp fallback or false gap", got)
	}
}

func TestMailboxCollectRewriteUnreadGapAndNativeID(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	first := collectRow("first", at, "identical")
	collectWrite(t, s.Path, first+collectRow("unread", at, "lost"), false)
	collectRun(t, o, s, now, int64(len(first)))
	collectWrite(t, s.Path, collectRow("new-native", at, "identical"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 3 || got[1].Kind != "gap" || got[2].ID != "new-native" {
		t.Fatal("unread gap or native identity", got)
	}
}

func TestMailboxCollectRewriteRescanAcrossTicks(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	row := collectRow("", at, "original")
	collectWrite(t, s.Path, row+row, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	collectWrite(t, s.Path, "{}\n"+row+row, false)
	collectRun(t, o, s, now, 3)
	raw, _ := o.CollectState(s.Path)
	var p mailboxCollectPosition
	if err := json.Unmarshal(raw, &p); err != nil || !p.Rewrite {
		t.Fatal("rescan not retained", err)
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	raw, _ = o.CollectState(s.Path)
	_ = json.Unmarshal(raw, &p)
	if p.Rewrite {
		t.Fatal("rescan never cleared")
	}
	collectWrite(t, s.Path, row, true)
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, _ := o.Backlog(); n != 3 {
		t.Fatal("rescan lost append", n)
	}
}

func TestMailboxCollectRewriteRareDuplicate(t *testing.T) {
	s, o, now := collectFixture(t)
	row := collectRow("", now.Format(time.RFC3339Nano), "original")
	collectWrite(t, s.Path, row, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	// Padding passes the old scan boundary before the moved no-ID row.
	collectWrite(t, s.Path, strings.Repeat("{}\n", len(row))+row, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, _ := o.Backlog(); n != 2 {
		t.Fatal("documented duplicate rule", n)
	}
}

func TestMailboxCollectReplacementPreservingSizeAndTime(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	collectWrite(t, s.Path, collectRow("one", at, "original"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	info, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := s.Path + ".new"
	if err := os.WriteFile(replacement, []byte(collectRow("two", at, "replaced")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, s.Path); err != nil {
		t.Fatal(err)
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 2 || got[1].ID != "two" {
		t.Fatal("replacement skipped by idle check")
	}
}

func TestMailboxCollectGapReplayAcrossAppend(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	first := collectRow("first", at, "first")
	collectWrite(t, s.Path, first+collectRow("unread", at, "lost"), false)
	collectRun(t, o, s, now, int64(len(first)))
	checkpoint, err := o.CollectState(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	collectWrite(t, s.Path, collectRow("new", at, "new"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	// Replaying a crash before the rewrite checkpoint must keep the saved gap
	// unchanged even when another append changes the source modification time.
	if err := o.CollectSave(s.Path, checkpoint, s.ID, ""); err != nil {
		t.Fatal(err)
	}
	collectWrite(t, s.Path, collectRow("later", at, "later"), true)
	collectRun(t, o, s, now.Add(time.Hour), mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 4 || got[1].Kind != "gap" || got[3].ID != "later" {
		t.Fatal("gap replay duplicated or reordered saved messages")
	}
}
