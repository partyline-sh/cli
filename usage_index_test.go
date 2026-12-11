package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsageLinesStreamsLongLines(t *testing.T) {
	prev := usageLineCap
	t.Cleanup(func() { usageLineCap = prev })
	usageLineCap = 1 << 20
	fits := strings.Repeat("a", 700<<10) // longer than the reader's buffer, under the cap
	over := strings.Repeat("b", 3<<20)   // over the cap
	exact := strings.Repeat("c", 1<<20)  // exactly the cap
	text := "first\n" + fits + "\n" + over + "\n" + exact + "\nlast\nhalf a li"
	var got []string
	read, skipped, done, err := usageLines(strings.NewReader(text), nil, func(b []byte) { got = append(got, string(b)) })
	if err != nil || !done || skipped != 1 || read != int64(len(text)-len("half a li")) {
		t.Fatalf("read %d of %d, skipped %d, done %v, err %v", read, len(text), skipped, done, err)
	}
	if len(got) != 4 || got[0] != "first" || got[1] != fits || got[2] != exact || got[3] != "last" {
		t.Errorf("lines: %d, lengths %d %d %d", len(got), len(got[0]), len(got[1]), len(got[2]))
	}
	// Out of time: the read stops between lines and says it is not done.
	calls := 0
	read, _, done, _ = usageLines(strings.NewReader(strings.Repeat("x\n", 2000)), func() bool { calls++; return calls > 1 }, func([]byte) {})
	if done || read == 0 || read >= 4000 || read%2 != 0 {
		t.Errorf("stopped read: %d bytes, done %v", read, done)
	}
}

func TestUsageIndexFiles(t *testing.T) {
	t.Run("rows past the committed length are not counted", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		want := f.report("day", 7).Total
		// A run that died after appending rows and before saving the index leaves this behind.
		f.append(filepath.Join(usageDir(), "rows-0.jsonl"), `{"f":1,"g":1,"day":"2026-03-02","utc_offset":"-07:00","home":"h","engine":"claude","model":"acme/secure-large","folder":"/work/alpha","session":"sess-a","input":999,"cache_write":0,"cache_read":0,"output":999}`+"\n")
		if got := f.report("day", 7).Total; got != want {
			t.Errorf("total = %+v, want %+v", got, want)
		}
		f.append(f.claudeFile("sess-a"), claudeUsageLine("2026-03-02T19:00:00Z", "req-20", "acme/secure-large", "/work/alpha", 1, 0, 0, 1))
		want.Input, want.Output = want.Input+1, want.Output+1
		for range 2 {
			if got := f.report("day", 7).Total; got != want {
				t.Errorf("total after the next append = %+v, want %+v", got, want)
			}
		}
	})

	t.Run("many appends are merged into a new rows file with the same totals", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		want := f.report("day", 7).Total
		prev := usageRowsSlack
		t.Cleanup(func() { usageRowsSlack = prev })
		usageRowsSlack = 10
		for i := range 60 {
			f.append(f.claudeFile("sess-a"), claudeUsageLine("2026-03-02T19:00:00Z", fmt.Sprintf("req-m%d", i), "acme/secure-large", "/work/alpha", 1, 0, 0, 2))
			want.Input, want.Output = want.Input+1, want.Output+2
			if got := f.report("day", 7).Total; got != want {
				t.Fatalf("total after append %d = %+v, want %+v", i, got, want)
			}
		}
		files, _ := filepath.Glob(filepath.Join(usageDir(), "rows-*.jsonl"))
		if len(files) != 1 || filepath.Base(files[0]) == "rows-0.jsonl" {
			t.Fatalf("rows files: %v, want one merged file", files)
		}
		if b, _ := os.ReadFile(files[0]); strings.Count(string(b), "\n") > 40 {
			t.Errorf("%s holds %d lines", filepath.Base(files[0]), strings.Count(string(b), "\n"))
		}
		if _, err := os.Stat(filepath.Join(usageDir(), "index.json")); err != nil {
			t.Error(err)
		}
	})

	t.Run("deleting the index only costs a rebuild", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		want := f.report("day", 7).Total
		if err := os.RemoveAll(usageDir()); err != nil {
			t.Fatal(err)
		}
		if got := f.report("day", 7).Total; got != want {
			t.Errorf("total = %+v, want %+v", got, want)
		}
	})

	t.Run("a worktree counts with its repository", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("no git")
		}
		f := newUsageFixture(t)
		repo := filepath.Join(f.home, "work", "gamma")
		tree := filepath.Join(f.home, "work", "gamma-tree")
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "start"}, {"worktree", "add", "-q", tree}} {
			if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		f.write(f.claudeFile("sess-c"),
			claudeUsageLine("2026-03-03T17:00:00Z", "req-30", "acme/secure-large", repo, 1, 0, 0, 1),
			claudeUsageLine("2026-03-03T17:00:01Z", "req-31", "acme/secure-large", tree, 2, 0, 0, 2))
		rows := f.report("project", 7).Rows
		if resolved, _ := filepath.EvalSymlinks(repo); len(rows) != 1 || (rows[0].Key != repo && rows[0].Key != resolved) || rows[0].Tokens != (usageTokens{3, 0, 0, 3}) {
			t.Errorf("rows = %+v, want one row for %s", rows, repo)
		}
	})
}

// An index of an older version is discarded and rebuilt: the report is right, the index is the
// current version, and the old index's rows files and counted-request sets are gone.
func TestUsageIndexOfAnOldVersionIsRebuilt(t *testing.T) {
	f := newUsageFixture(t)
	f.seed()
	dir := filepath.Join(f.home, ".partyline", "usage")
	// A version-4 index that claims a great deal was already counted, in a rows file of its own.
	f.write(filepath.Join(dir, "rows-3.jsonl"), `{"f":1,"g":1,"day":"2026-03-02","utc_offset":"-07:00","home":"","engine":"claude","model":"acme/secure-large","folder":"/work/alpha","session":"old","input":999999,"cache_write":0,"cache_read":0,"output":0,"reported_cost":12.5}`+"\n")
	f.write(filepath.Join(dir, "rows-1.jsonl"), "left over\n")
	f.write(filepath.Join(dir, "seen", "1-1.bin"), "12345678")
	f.write(filepath.Join(dir, "index.json"), `{"version":4,"next":1,"rows_file":"rows-3.jsonl","rows_size":250,"sources":{"/gone.jsonl":{"id":1,"gen":1,"engine":"claude","offset":10,"size":10}}}`)

	for range 2 { // the second run reads the rebuilt index and says the same
		rep := f.report("day", 7)
		if rep.Total != (usageTokens{1211, 22, 908, 151}) {
			t.Fatalf("total from an old index = %+v; want the seeded history, counted once", rep.Total)
		}
	}
	var ix usageIndex
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil || json.Unmarshal(b, &ix) != nil || ix.Version != usageIndexVersion || ix.Version == 4 {
		t.Fatalf("index.json after the rebuild: %s %v", b, err)
	}
	for _, old := range []string{"rows-3.jsonl", "rows-1.jsonl"} {
		if _, err := os.Stat(filepath.Join(dir, old)); !os.IsNotExist(err) && old != ix.RowsFile {
			t.Errorf("the old index's %s is still there", old)
		}
	}
	// The rebuilt index may keep a set under the same name (source 1, generation 1): what must be
	// gone is the old index's content.
	if b, err := os.ReadFile(filepath.Join(dir, "seen", "1-1.bin")); err == nil && strings.Contains(string(b), "12345678") {
		t.Errorf("the old index's set of counted requests is still there: %q", b)
	}
	if rows, _ := filepath.Glob(filepath.Join(dir, "rows-*.jsonl")); len(rows) != 1 {
		t.Errorf("rows files after the rebuild: %v", rows)
	}
}
