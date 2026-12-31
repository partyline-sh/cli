package cluster

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestOwnershipAndUsageSurviveReplay(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	requireOK(t, err)
	now := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	enroll := func(name string) string {
		inv, err := db.Invite(now)
		requireOK(t, err)
		token, err := Secret()
		requireOK(t, err)
		requireOK(t, db.Enroll(inv.Invitation, token, name, now))
		id := Fingerprint(token)
		if db.Authorized(id) {
			t.Fatal("pending credential authorized")
		}
		if err := db.Enroll(inv.Invitation, token, "replay", now); err == nil {
			t.Fatal("used invitation accepted")
		}
		if err := db.Action(id, "approve", "wrong"); err == nil {
			t.Fatal("wrong fingerprint accepted")
		}
		requireOK(t, db.Action(id, "approve", id))
		return id
	}
	workers := []string{enroll("one"), enroll("two")}
	requireOK(t, db.RecordHealth(workers[0], &Health{Live: 3, Paused: 1}))
	inventory, err := db.Machines(now)
	requireOK(t, err)
	if len(inventory) != 2 || inventory[0].Health == nil || inventory[0].Health.Live != 3 {
		t.Fatal("missing worker health")
	}
	requireOK(t, db.RecordHealth(workers[0], nil))
	inventory, err = db.Machines(now)
	requireOK(t, err)
	if inventory[0].Health != nil {
		t.Fatal("worker health retained after opting out")
	}
	spec := Spec{Job: "example.org/team/project#news", Definition: Fingerprint("definition"), Head: "abcdef"}
	requireOK(t, db.Schedule(spec, now, "queued"))
	edited := spec
	edited.Definition = Fingerprint("new")
	requireOK(t, db.Schedule(edited, now, "queued"))
	tasks, err := db.Tasks()
	requireOK(t, err)
	if len(tasks) != 1 || tasks[0].Spec != spec {
		t.Fatal(tasks)
	}
	var wg sync.WaitGroup
	results := make([]*Task, 2)
	errs := make([]error, 2)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = db.Poll(workers[i], "test", nil, nil, []Spec{spec}, now)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		requireOK(t, err)
	}
	if (results[0] == nil) == (results[1] == nil) {
		t.Fatal("expected exactly one winner")
	}
	idx := 0
	if results[0] == nil {
		idx = 1
	}
	winner, other := workers[idx], workers[1-idx]
	task := results[idx]
	requireOK(t, db.Close())
	db, err = Open(dir)
	requireOK(t, err)
	defer db.Close()
	machines, err := db.Machines(now.Add(24 * time.Hour))
	requireOK(t, err)
	for _, m := range machines {
		if m.Online {
			t.Fatal("stale machine online")
		}
	}
	if err := db.Action(winner, "remove", ""); !errors.Is(err, ErrOwned) {
		t.Fatal("removed active owner", err)
	}
	r, err := db.Poll(other, "test", nil, nil, []Spec{spec}, now.Add(time.Hour))
	requireOK(t, err)
	if r != nil {
		t.Fatal("partition reassignment")
	}
	r, err = db.Poll(winner, "test", nil, nil, nil, now.Add(time.Hour))
	requireOK(t, err)
	if r == nil || r.ID != task.ID || r.Attempt != 1 {
		t.Fatal("reply lost assignment", r)
	}
	res := Result{ID: task.ID, State: "succeeded", Delivery: "delivered", Attempt: 2}
	if err = db.Finish(winner, res); err == nil {
		t.Fatal("stale attempt")
	}
	res.Attempt = 1
	if err = db.Finish(other, res); err == nil {
		t.Fatal("foreign receipt")
	}
	requireOK(t, db.Finish(winner, res))
	requireOK(t, db.Finish(winner, res))
	g := Generation{task.ID, 2, &Tokens{Input: 5, CacheRead: 12}}
	requireOK(t, db.Ingest(winner, g))
	requireOK(t, db.Ingest(winner, g))
	g.Generation = 1
	g.Tokens = nil
	requireOK(t, db.Ingest(winner, g))
	sums, err := db.Usage()
	requireOK(t, err)
	if len(sums) != 1 || sums[0].Runs != 1 || sums[0].Tokens.Input != 5 || sums[0].Tokens.CacheRead != 12 {
		t.Fatal(sums)
	}
	g.Generation = 3
	requireOK(t, db.Ingest(winner, g))
	sums, err = db.Usage()
	requireOK(t, err)
	if sums[0].Missing != 1 || sums[0].Tokens.Input != 0 {
		t.Fatal("generation replacement", sums)
	}
	inv, err := db.Invite(now)
	requireOK(t, err)
	tok, _ := Secret()
	if err = db.Enroll(inv.Invitation, tok, "late", now.Add(10*time.Minute)); err == nil {
		t.Fatal("expired invite")
	}
	requireOK(t, db.Action(winner, "remove", ""))
	if db.Authorized(winner) {
		t.Fatal("revoked token accepted")
	}
}

func TestCompleteIndexGeneration(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	requireOK(t, err)
	now := time.Now()
	enroll := func(name string) string {
		i, e := db.Invite(now)
		requireOK(t, e)
		k, e := Secret()
		requireOK(t, e)
		requireOK(t, db.Enroll(i.Invitation, k, name, now))
		id := Fingerprint(k)
		requireOK(t, db.Action(id, "approve", id))
		return id
	}
	a, b := enroll("one"), enroll("two")
	entry := IndexEntry{Source: Fingerprint("session:fixture"), Sequence: 1, Lines: []IndexLine{{Day: "2026-12-12", Offset: "-08:00", Engine: "codex", Model: "model", Role: "session", Tokens: Tokens{Input: 5}}}}
	requireOK(t, db.SyncIndex(a, []IndexEntry{entry}))
	requireOK(t, db.Close())
	db, err = Open(dir)
	requireOK(t, err)
	defer db.Close()
	requireOK(t, db.SyncIndex(a, []IndexEntry{entry}))
	requireOK(t, db.SyncIndex(b, []IndexEntry{entry}))
	newer := entry
	newer.Sequence = 2
	newer.Lines = []IndexLine{{Day: "2026-12-13", Offset: "-08:00", Engine: "codex", Model: "model", Role: "session", Tokens: Tokens{CacheRead: 11}}}
	requireOK(t, db.SyncIndex(a, []IndexEntry{newer}))
	requireOK(t, db.SyncIndex(a, []IndexEntry{entry}))
	report, err := db.IndexReport("2026-12-12", "2026-12-13")
	requireOK(t, err)
	if len(report) != 1 || report[0].Worker != a || report[0].Tokens.CacheRead != 11 || report[0].Day != "2026-12-13" {
		t.Fatal(report)
	}
	newer.Sequence = 3
	newer.Lines = []IndexLine{}
	requireOK(t, db.SyncIndex(a, []IndexEntry{newer}))
	report, err = db.IndexReport("2026-12-12", "2026-12-13")
	requireOK(t, err)
	if len(report) != 0 {
		t.Fatal("tombstone ignored", report)
	}
}
func TestExistingCoordinatorRefusesMissingLedger(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenExisting(dir); err == nil {
		t.Fatal("created missing database on read")
	}
	db, err := Open(dir)
	requireOK(t, err)
	requireOK(t, db.Close())
	db, err = OpenExisting(dir)
	requireOK(t, err)
	requireOK(t, db.Close())
}
