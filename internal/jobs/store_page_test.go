package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStorePage(t *testing.T) {
	s := Store{Root: t.TempDir()}
	at := time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC)
	for i := 0; i < 31; i++ {
		r := Run{ID: fmt.Sprintf("run-%02d", i), JobID: fmt.Sprintf("repo#job-%d", i%3), Started: at.Add(time.Duration(i/2) * time.Minute), State: Succeeded}
		if err := s.Save(r); err != nil {
			t.Fatal(err)
		}
		// Nested metadata is an artifact, not a run. It must never enter the list.
		nested := filepath.Join(s.Dir(r.JobID, r.ID), "result")
		if err := os.MkdirAll(nested, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(nested, "run.json"), []byte(`{"id":"artifact","started":"2099-01-01T00:00:00Z"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Root, "ignored"), []byte("bad metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	var before *Run
	var all []Run
	for {
		page, more, err := s.Page(before, 7)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) > 7 {
			t.Fatal("unbounded page")
		}
		all = append(all, page...)
		if !more {
			break
		}
		last := page[len(page)-1]
		before = &last
	}
	if len(all) != 31 {
		t.Fatalf("wanted 31, got %d", len(all))
	}
	seen := map[string]bool{}
	for i, r := range all {
		if seen[r.ID] {
			t.Fatal("duplicate across page boundary")
		}
		seen[r.ID] = true
		if i > 0 && !RunNewer(all[i-1], r) {
			t.Fatal("unstable order for tied timestamps")
		}
	}
	page, more, err := (Store{Root: filepath.Join(t.TempDir(), "missing")}).Page(nil, 7)
	if err != nil || more || len(page) != 0 {
		t.Fatalf("missing root: %v %v %v", page, more, err)
	}
}
