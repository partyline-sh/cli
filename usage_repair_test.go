package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What the index does when a history file or its own files are not as it left them.

func TestUsageCountsARequestOncePerFile(t *testing.T) {
	line := func(i, out int) string {
		return claudeUsageLine("2026-03-02T18:00:00Z", fmt.Sprintf("req-%d", i), "acme/secure-large", "/work/alpha", 100, 0, 0, out)
	}

	t.Run("a request written again in a later read, many requests on", func(t *testing.T) {
		f := newUsageFixture(t)
		var lines []string
		for i := range 40 {
			lines = append(lines, line(i, 10))
		}
		f.write(f.claudeFile("sess-r"), lines...)
		if got := f.report("day", 7).Total; got != (usageTokens{4000, 0, 0, 400}) {
			t.Fatalf("first read = %+v", got)
		}
		// req-0 is 39 requests back, far outside the few kept in full; req-39 is the last one, still
		// being written, so its last line wins.
		f.append(f.claudeFile("sess-r"), line(0, 10)+line(39, 25)+line(40, 10))
		for range 2 {
			if got := f.report("day", 7).Total; got != (usageTokens{4100, 0, 0, 425}) {
				t.Errorf("after the repeats = %+v, want 4100 input and 425 output", got)
			}
		}
		// The ids themselves are in none of the index's files: only hashes of them.
		_ = filepath.WalkDir(usageDir(), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("req-")) {
					t.Errorf("%s holds a request id", p)
				}
			}
			return nil
		})
		if files, _ := filepath.Glob(filepath.Join(usageDir(), "seen", "*.bin")); len(files) != 1 {
			t.Errorf("seen files: %v", files)
		} else if info, _ := os.Stat(files[0]); info.Size() != 8*41 {
			t.Errorf("the set holds %d bytes, want 8 for each of 41 requests", info.Size())
		}
	})

	t.Run("the set is bounded, and past the bound a far repeat in a later read counts again", func(t *testing.T) {
		f := newUsageFixture(t)
		prev := usageSeenMax
		t.Cleanup(func() { usageSeenMax = prev })
		usageSeenMax = 5
		var lines []string
		for i := range 30 {
			lines = append(lines, line(i, 10))
		}
		f.write(f.claudeFile("sess-r"), lines...)
		f.report("day", 7)
		if files, _ := filepath.Glob(filepath.Join(usageDir(), "seen", "*.bin")); len(files) != 1 {
			t.Fatalf("seen files: %v", files)
		} else if info, _ := os.Stat(files[0]); info.Size() != 8*5 {
			t.Errorf("the set holds %d bytes, want the bound of 5 requests", info.Size())
		}
		// Inside the bound (req-2): once. Among the last few of the earlier read (req-28): once, last line wins.
		f.append(f.claudeFile("sess-r"), line(2, 10)+line(28, 12))
		if got := f.report("day", 7).Total; got != (usageTokens{3000, 0, 0, 302}) {
			t.Errorf("repeats the set and the recent ones cover = %+v", got)
		}
		// Past the bound and far back (req-10): this is the stated limit, counted again.
		f.append(f.claudeFile("sess-r"), line(10, 10))
		if got := f.report("day", 7).Total; got != (usageTokens{3100, 0, 0, 312}) {
			t.Errorf("a far repeat past the bound = %+v, want it counted again (the documented limit)", got)
		}
	})

	t.Run("a set written by a run that died before saving the index is not read", func(t *testing.T) {
		f := newUsageFixture(t)
		f.write(f.claudeFile("sess-r"), line(0, 10))
		f.report("day", 7)
		files, _ := filepath.Glob(filepath.Join(usageDir(), "seen", "*.bin"))
		if len(files) != 1 {
			t.Fatal(files)
		}
		var raw [8]byte
		h := usageRequestHash("req-7")
		for i := range raw {
			raw[i] = byte(h >> (8 * i))
		}
		f.append(files[0], string(raw[:])) // as if req-7 had been counted, with no index saved
		f.append(f.claudeFile("sess-r"), line(7, 10))
		if got := f.report("day", 7).Total; got != (usageTokens{200, 0, 0, 20}) {
			t.Errorf("total = %+v", got)
		}
	})
}

func TestUsageIndexRepairsItself(t *testing.T) {
	t.Run("a file rewritten in place is read again", func(t *testing.T) {
		f := newUsageFixture(t)
		p := f.claudeFile("sess-w")
		f.write(p, claudeUsageLine("2026-03-02T18:00:00Z", "req-0", "acme/secure-large", "/work/alpha", 100, 0, 0, 10))
		f.report("day", 7)
		// The same inode, truncated and written longer than before.
		fh, err := os.OpenFile(p, os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"req-a", "req-b", "req-c"} {
			_, _ = fh.WriteString(claudeUsageLine("2026-03-02T18:00:00Z", id, "acme/secure-large", "/work/alpha", 5, 0, 0, 5))
		}
		fh.Close()
		for range 2 {
			if got := f.report("day", 7).Total; got != (usageTokens{15, 0, 0, 15}) {
				t.Errorf("total = %+v, want what the file holds now", got)
			}
		}
		// An ordinary append is still read from the offset, not from the start.
		starts := map[string]int64{}
		usageReadFrom = func(path string, offset int64) { starts[path] = offset }
		info, _ := os.Stat(p)
		f.append(p, claudeUsageLine("2026-03-02T18:00:01Z", "req-d", "acme/secure-large", "/work/alpha", 1, 0, 0, 1))
		if got := f.report("day", 7).Total; got != (usageTokens{16, 0, 0, 16}) || starts[p] != info.Size() {
			t.Errorf("after an append: %+v, read from %v", got, starts)
		}
	})

	t.Run("an unreadable file is reported and does not hold the index at still indexing", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		prev := usageOpenFile
		t.Cleanup(func() { usageOpenFile = prev })
		blocked := f.claudeFile("sess-a")
		usageOpenFile = func(path string) (*os.File, error) {
			if path == blocked {
				return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("permission denied")}
			}
			return os.Open(path)
		}
		for range 2 {
			rep := f.report("day", 7)
			if rep.Index.State != "complete" || len(rep.Index.Unreadable) != 1 || rep.Index.Unreadable[0] != (usageUnreadable{File: blocked, Reason: "permission denied"}) {
				t.Fatalf("index = %+v", rep.Index)
			}
			if rep.Total != (usageTokens{1101, 2, 603, 94}) || rep.Index.FilesIndexed != 2 || rep.Index.Files != 3 {
				t.Errorf("total = %+v, index %+v", rep.Total, rep.Index)
			}
			out, _ := json.Marshal(rep)
			if !strings.Contains(string(out), `"unreadable":[{"file":`) {
				t.Errorf("--json: %s", out)
			}
			var text strings.Builder
			usagePrint(&text, rep)
			if !strings.Contains(text.String(), "1 history file could not be read") || !strings.Contains(text.String(), "permission denied") || strings.Contains(text.String(), "still indexing") {
				t.Errorf("text:\n%s", text.String())
			}
		}
		usageOpenFile = prev
		if rep := f.report("day", 7); rep.Total != (usageTokens{1211, 22, 908, 151}) || len(rep.Index.Unreadable) != 0 {
			t.Errorf("once readable: %+v, %+v", rep.Total, rep.Index)
		}
	})

	t.Run("a deleted rows file means a rebuild, not zeros", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		want := f.report("day", 7).Total
		if err := os.Remove(filepath.Join(usageDir(), "rows-0.jsonl")); err != nil {
			t.Fatal(err)
		}
		if got := f.report("day", 7).Total; got != want {
			t.Errorf("after the rows file was deleted = %+v, want %+v", got, want)
		}
		f.append(f.claudeFile("sess-a"), claudeUsageLine("2026-03-02T18:10:00Z", "req-n", "acme/secure-large", "/work/alpha", 1, 0, 0, 1))
		want.Input, want.Output = want.Input+1, want.Output+1
		for range 2 {
			if got := f.report("day", 7).Total; got != want {
				t.Errorf("after an append = %+v, want %+v", got, want)
			}
		}
		files, _ := filepath.Glob(filepath.Join(usageDir(), "rows-*.jsonl"))
		for _, p := range files {
			if b, _ := os.ReadFile(p); bytes.IndexByte(b, 0) >= 0 {
				t.Errorf("%s has a gap of zero bytes", p)
			}
		}
		if len(files) != 1 {
			t.Errorf("rows files: %v", files)
		}
		// A rows file cut short is the same loss.
		if err := os.Truncate(files[0], 10); err != nil {
			t.Fatal(err)
		}
		if got := f.report("day", 7).Total; got != want {
			t.Errorf("after the rows file was cut short = %+v, want %+v", got, want)
		}
	})

	t.Run("a linked history folder is read; links inside it are not followed", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		want := f.report("day", 7).Total
		elsewhere := t.TempDir()
		for _, root := range []string{filepath.Join(f.home, ".codex", "sessions"), filepath.Join(f.home, ".claude", "projects")} {
			moved := filepath.Join(elsewhere, filepath.Base(filepath.Dir(root))+"-"+filepath.Base(root))
			if err := os.Rename(root, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, root); err != nil {
				t.Fatal(err)
			}
		}
		// Inside the linked folder: a link to another folder of history, and a link to a history file.
		outside := filepath.Join(elsewhere, "outside")
		f.write(filepath.Join(outside, "sess-o.jsonl"), claudeUsageLine("2026-03-02T18:00:00Z", "req-o", "acme/secure-large", "/work/alpha", 7000, 0, 0, 7000))
		if err := os.Symlink(outside, filepath.Join(f.home, ".claude", "projects", "-linked")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "sess-o.jsonl"), filepath.Join(f.home, ".claude", "projects", "-work-alpha", "sess-link.jsonl")); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(usageDir()); err != nil {
			t.Fatal(err)
		}
		rep := f.report("day", 7)
		if rep.Total != want || rep.Index.Files != 3 {
			t.Errorf("through linked folders: %+v with %d files, want %+v with 3", rep.Total, rep.Index.Files, want)
		}
	})
}
