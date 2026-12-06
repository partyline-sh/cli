package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMailboxCollectIdleWatcherDoesNotChangeFiles(t *testing.T) {
	s, o, now := collectFixture(t)
	collectWrite(t, s.Path, collectRow("one", now.Format(time.RFC3339Nano), "one"), false)
	discover := func(time.Time) []mailboxSource { return []mailboxSource{s} }
	tick := func(at time.Time) {
		t.Helper()
		if err := collectMailboxTickWithOutbox(at, collectPhones, discover, o); err != nil {
			t.Fatal(err)
		}
	}
	tick(now)
	var paths []string
	var before []os.FileInfo
	if err := filepath.WalkDir(relayDir(), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		paths = append(paths, path)
		before = append(before, info)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		tick(now.Add(time.Duration(i) * time.Minute))
	}
	for i, path := range paths {
		after, err := os.Stat(path)
		if err != nil || !after.ModTime().Equal(before[i].ModTime()) || after.Size() != before[i].Size() {
			t.Fatal("idle watcher changed private store", path, err)
		}
	}
}
