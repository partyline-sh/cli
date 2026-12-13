package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A session that started outside a boundary and later worked inside one is inside it, for
// search: any folder a line of it names decides. It is not indexed when the boundary exists,
// and it is purged when the boundary is declared later, without its file being read again.
func TestSearchSessionThatWorkedInABoundaryIsInside(t *testing.T) {
	f, inside, outside := searchBoundaryFixture(t)
	// claude: the folder changes part way; codex: a later turn names another folder.
	moved := f.claude("moved",
		searchClaudeSaid("user", outside, "2026-03-01T10:00:00Z", "starting with the heron outside"),
		searchClaudeSaid("assistant", outside, "2026-03-01T10:00:01Z", "heron noted"),
		searchClaudeResult("2026-03-01T10:00:02Z", "t1", "x"),
		searchJSON(map[string]any{"type": "user", "cwd": inside, "timestamp": "2026-03-01T10:00:03Z", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t2", "content": "x"}}}}),
		searchClaudeSaid("user", outside, "2026-03-01T10:00:04Z", "and then the quetzal clause"))
	f.codex("turned", outside,
		searchCodexSaid("user", "2026-03-02T09:00:02Z", "the quetzal from codex"),
		searchJSON(map[string]any{"type": "turn_context", "timestamp": "2026-03-02T09:00:03Z", "payload": map[string]any{"cwd": filepath.Join(inside, "sub"), "model": "m"}}),
		searchCodexSaid("user", "2026-03-02T09:00:04Z", "more quetzal"))

	// With no boundary both are indexed, and the folders they worked in are kept with them.
	f.run()
	if got := f.find("quetzal"); len(got) != 2 {
		t.Fatalf("before the boundary: %q", searchSessionsOf(got))
	}
	// Declared afterwards: both are purged by `ptln boundary add`, from the folders kept with
	// them. The files are not read again: they are made unreadable first.
	var out bytes.Buffer
	if err := os.Chmod(moved, 0o000); err != nil {
		t.Fatal(err)
	}
	if err := boundaryAdd(inside, map[string]string{"--engines": "claude"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(moved, 0o644)
	if strings.Contains(f.onDisk(), "quetzal") || len(f.find("heron")) != 1 {
		t.Fatalf("after the boundary was declared, the index still holds a session that worked in it: %q\n%s", f.rows(), out.String())
	}
	// Built again from nothing while the boundary exists: neither is ever written into it.
	if err := os.RemoveAll(searchDir()); err != nil {
		t.Fatal(err)
	}
	cov := f.run()
	if strings.Contains(f.onDisk(), "quetzal") || cov.InBoundary != 4 || searchSessionsOf(f.find("heron")) != "claude:out1" {
		t.Fatalf("indexed with the boundary declared: %+v %q", cov, f.rows())
	}
	// A session already indexed whose next line is inside the boundary loses what was read.
	f.append(f.claudePath("out1"), searchClaudeSaid("user", inside, "2026-03-01T12:00:00Z", "now in the boundary"))
	if f.run(); len(f.rows()) != 0 || strings.Contains(f.onDisk(), "heron") {
		t.Fatalf("a session that moved into the boundary kept its rows: %q", f.rows())
	}
}

// A session in a worktree that was removed before the boundary was declared: boundaryFor cannot
// tie a folder that is gone to its repository, so partyline's record of worktrees is asked. A
// folder that is gone and tied to nothing is not indexed while a boundary is declared.
func TestSearchRemovedWorktreeOfABoundarysRepository(t *testing.T) {
	f := newSearchFixture(t)
	onMac(t)
	repo, plain := realDir(t, t.TempDir(), "secure"), realDir(t, t.TempDir(), "plain")
	gone := filepath.Join(filepath.Dir(repo), "secure-fix")
	b, _ := json.Marshal(map[string]string{gone: repo})
	if err := os.WriteFile(wtIndexPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	f.claude("wt", searchClaudeSaid("user", filepath.Join(gone, "pkg"), "2026-03-01T10:00:00Z", "the zebrafinch in a removed worktree"))
	f.claude("lost", searchClaudeSaid("user", "/nowhere/at/all", "2026-03-01T10:00:00Z", "the osprey in a folder that is gone"))
	f.claude("here", searchClaudeSaid("user", plain, "2026-03-01T10:00:00Z", "the heron in a folder that exists"))
	if cov := f.run(); cov.Sessions != 3 || len(f.rows()) != 3 {
		t.Fatalf("with no boundary: %+v", cov) // nothing is declared: a folder that is gone is as any other
	}
	var out bytes.Buffer
	if err := boundaryAdd(repo, map[string]string{"--engines": "claude"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if got := f.rows(); len(got) != 1 || !strings.Contains(got[0], "heron") || strings.Contains(f.onDisk(), "zebrafinch") || strings.Contains(f.onDisk(), "osprey") {
		t.Fatalf("after the repository became a boundary: %q", got)
	}
	if cov := f.run(); cov.InBoundary != 2 || cov.Sessions != 1 {
		t.Fatalf("coverage: %+v", cov)
	}
	// The record ties a removed worktree to a repository that is in no boundary: it is indexed.
	other := realDir(t, t.TempDir(), "other")
	b, _ = json.Marshal(map[string]string{gone: repo, "/gone/tree": other})
	if err := os.WriteFile(wtIndexPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	f.claude("tied", searchClaudeSaid("user", "/gone/tree/sub", "2026-03-01T10:00:00Z", "the kestrel in a worktree of another repository"))
	if f.run(); searchSessionsOf(f.find("kestrel")) != "claude:tied" {
		t.Fatalf("a removed worktree of a repository outside every boundary: %q", f.rows())
	}
}

// Membership answers are kept: a run with nothing changed asks nothing (an answer can cost git
// processes), a change to the boundaries file asks again, a run that is out of time asks
// nothing and leaves what it did not reach unshown, and the All sessions screen never asks.
func TestSearchKeepsMembershipAnswers(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	declareBoundaries(t, open(realDir(t, t.TempDir(), "another")))
	asks := f.asks()
	f.run()
	if *asks == 0 || len(f.find("zebrafinch")) != 2 {
		t.Fatalf("the first run: %d answers", *asks)
	}
	*asks = 0
	f.run()
	if rep, err := searchBuild(searchQuery{Words: "zebrafinch", Limit: 10}, searchMode{}); err != nil || len(rep.Results) != 2 || *asks != 0 {
		t.Fatalf("runs with nothing changed asked %d times (%v)", *asks, err)
	}
	if hits := searchMenuHits("zebrafinch"); len(hits) != 2 || *asks != 0 {
		t.Fatalf("the screen: %d sessions, %d answers", len(hits), *asks)
	}

	// The boundaries file changes. Before any run: nothing asked by a query or by the screen,
	// and nothing shown that the kept answers no longer cover.
	time.Sleep(10 * time.Millisecond)
	declareBoundaries(t, open(inside))
	if hits := searchMenuHits("zebrafinch"); len(hits) != 0 || len(searchMenuHits("heron")) != 0 || *asks != 0 {
		t.Fatalf("the screen after the file changed: %d sessions, %d answers", len(hits), *asks)
	}
	// A run with no time asks nothing, removes nothing, and says what is left to check.
	cov, _, err := searchRun(0, true)
	if err != nil || *asks != 0 || cov.Unchecked == 0 || cov.State != "still indexing" || len(f.rows()) != 4 || len(f.find("zebrafinch")) != 0 {
		t.Fatalf("a run with no time: %+v, %d answers, %d rows", cov, *asks, len(f.rows()))
	}
	if line := searchCoverageLine(cov); !strings.Contains(line, "still to check against the data boundaries") {
		t.Errorf("coverage line: %q", line)
	}
	// The next run asks again and purges.
	if cov := f.run(); *asks == 0 || cov.Unchecked != 0 || len(f.rows()) != 1 || len(f.find("heron")) != 1 {
		t.Fatalf("the next run: %+v, %d answers, rows %q", cov, *asks, f.rows())
	}
	// A kept answer older than searchMemberAge is asked again when there is time.
	db, _ := searchOpen()
	_, _ = db.Exec(`UPDATE membership SET asked = 1`)
	_ = db.Close()
	*asks = 0
	if f.run(); *asks == 0 {
		t.Error("an old answer was never asked again")
	}
}

// `ptln search --reindex` reads in slices and gives the lock up between them, so
// `ptln boundary add` purges without waiting for the whole history.
func TestSearchReindexYieldsToABoundary(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	f.run()
	prev := searchBetweenSlices
	t.Cleanup(func() { searchBetweenSlices = prev })
	// The first slice stops before it has read everything; the boundary is declared in the gap.
	declared := false
	searchBetweenSlices = func() {
		if declared {
			return
		}
		declared = true
		done := make(chan error, 1)
		go func() {
			done <- boundaryAdd(inside, map[string]string{"--engines": "claude"}, strings.NewReader(""), new(bytes.Buffer))
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("boundary add waited for the reindex")
		}
	}
	slices := 0
	prevSlice := searchSliceFor
	t.Cleanup(func() { searchSliceFor = prevSlice })
	searchSliceFor = func() time.Duration {
		if slices++; slices == 1 {
			return 0 // out of time at once: sessions are left for the next slice
		}
		return time.Minute
	}
	rep, err := searchBuild(searchQuery{}, searchMode{reindex: true})
	if err != nil || !declared || rep.Index.Pending != 0 || rep.Index.InBoundary != 2 || len(f.rows()) != 1 || strings.Contains(f.onDisk(), "zebrafinch") {
		t.Fatalf("--reindex across a boundary add: %+v %v rows %q", rep.Index, err, f.rows())
	}
}
