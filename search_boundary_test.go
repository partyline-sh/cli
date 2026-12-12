package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// searchBoundaryFixture is two sessions, one working in folder inside and one in folder outside,
// each saying a word nothing else says.
func searchBoundaryFixture(t *testing.T) (f *searchFixture, inside, outside string) {
	t.Helper()
	f = newSearchFixture(t)
	onMac(t)
	inside, outside = realDir(t, t.TempDir(), "secure"), realDir(t, t.TempDir(), "plain")
	f.write(filepath.Join(f.home, ".claude", "projects", "-secure", "in1.jsonl"),
		searchClaudeSaid("user", filepath.Join(inside, "sub"), "2026-03-01T10:00:00Z", "the zebrafinch contract terms"),
		searchClaudeSaid("assistant", filepath.Join(inside, "sub"), "2026-03-01T10:00:01Z", "zebrafinch noted"))
	f.codex("in2", inside, searchCodexSaid("user", "2026-03-02T09:00:02Z", "more about the zebrafinch"))
	f.claude("out1", searchClaudeSaid("user", outside, "2026-03-01T10:00:00Z", "the heron is public"))
	if err := os.MkdirAll(filepath.Join(inside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f, inside, outside
}

// A session whose folder is in a boundary is never read into the index, and is counted as such.
func TestSearchLeavesOutABoundarysSessions(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	declareBoundaries(t, open(inside))
	cov := f.run()
	if cov.InBoundary != 2 || cov.Sessions != 1 || cov.Indexed != 1 || cov.Pending != 0 {
		t.Fatalf("coverage: %+v", cov)
	}
	if got := searchSessionsOf(f.find("zebrafinch")); got != "" {
		t.Errorf("a boundary's conversation is found: %q", got)
	}
	if strings.Contains(f.onDisk(), "zebrafinch") {
		t.Error("a boundary's conversation was written into the index")
	}
	if got := searchSessionsOf(f.find("heron")); got != "claude:out1" {
		t.Errorf("the session outside: %q", got)
	}
	if line := searchCoverageLine(cov); !strings.Contains(line, "2 sessions in a data boundary not indexed") {
		t.Errorf("coverage line: %q", line)
	}
	// It stays out while it grows.
	f.append(filepath.Join(f.home, ".claude", "projects", "-secure", "in1.jsonl"), searchClaudeSaid("user", filepath.Join(inside, "sub"), "2026-03-01T11:00:00Z", "zebrafinch again"))
	if f.run(); strings.Contains(f.onDisk(), "zebrafinch") {
		t.Error("a boundary's conversation was read when it grew")
	}
}

// A folder that joins a boundary after its sessions were indexed: `ptln boundary add` removes
// their rows at once, a query in between does not show them, and nothing of them is left in
// the file.
func TestSearchPurgesWhenAFolderJoinsABoundary(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	f.run()
	if got := f.find("zebrafinch"); len(got) != 2 {
		t.Fatalf("before the boundary: %q", searchSessionsOf(got))
	}
	// A set-aside copy of a damaged index cannot be purged row by row: it goes too.
	if err := os.WriteFile(searchQuarantinePath(), []byte("zebrafinch"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := boundaryAdd(inside, map[string]string{"--engines": "claude"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "the conversations of 2 sessions in a boundary were removed from the search index") {
		t.Errorf("boundary add said: %s", out.String())
	}
	if got := f.rows(); len(got) != 1 || !strings.Contains(got[0], "heron") {
		t.Fatalf("rows after the boundary: %q", got)
	}
	if strings.Contains(f.onDisk(), "zebrafinch") {
		t.Error("the purged text is still in the index's files")
	}
	if cov := f.run(); cov.InBoundary != 2 || cov.Sessions != 1 || len(f.find("zebrafinch")) != 0 {
		t.Fatalf("the next run: %+v", cov)
	}
}

// The same, for a boundary declared by editing the file: a query before the next run does not
// show the rows, and the next run removes them before it reads anything.
func TestSearchPurgesOnTheNextRun(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	f.run()
	declareBoundaries(t, open(inside))
	if got := searchSessionsOf(f.find("zebrafinch")); got != "" {
		t.Errorf("a query before the purge shows %q", got)
	}
	f.run()
	if got := f.rows(); len(got) != 1 || strings.Contains(f.onDisk(), "zebrafinch") {
		t.Fatalf("rows after the next run: %q", got)
	}
	// The boundary removed: its sessions may be indexed again.
	declareBoundaries(t)
	_ = os.Remove(boundariesSeenPath())
	if cov := f.run(); cov.InBoundary != 0 || len(f.find("zebrafinch")) != 2 {
		t.Fatalf("after the boundary was removed: %+v", cov)
	}
}

// When membership cannot be answered, nothing is indexed and what was indexed is removed.
func TestSearchFailsClosedWhenMembershipIsUnknown(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	f.run()
	if len(f.rows()) != 4 {
		t.Fatalf("rows: %q", f.rows())
	}
	// A boundaries file nobody can read, and no last-good list beside it.
	declareBoundaries(t, open(inside))
	if err := os.WriteFile(boundariesPath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(boundariesListPath())
	_ = os.Remove(boundariesSeenPath())
	if _, err := boundaryFor(inside); err == nil {
		t.Fatal("the fixture does not make membership unanswerable")
	}
	if got := f.find("heron"); len(got) != 0 {
		t.Errorf("a query with membership unknown shows %q", searchSessionsOf(got))
	}
	cov := f.run()
	if len(f.rows()) != 0 || cov.Sessions != 0 || cov.InBoundary != 3 || strings.Contains(f.onDisk(), "zebrafinch") || strings.Contains(f.onDisk(), "heron") {
		t.Fatalf("with membership unknown: %q %+v", f.rows(), cov)
	}
	// A session whose engine recorded no folder cannot be said to be outside a declared boundary.
	declareBoundaries(t, open(inside))
	f.claude("nofolder", searchJSON(map[string]any{"type": "user", "timestamp": "2026-03-01T10:00:00Z", "message": map[string]any{"role": "user", "content": "the osprey with no folder"}}))
	if f.run(); len(f.find("osprey")) != 0 || len(f.find("heron")) != 1 {
		t.Error("a session with no recorded folder was indexed while a boundary is declared")
	}
	declareBoundaries(t)
	_ = os.Remove(boundariesSeenPath())
	if f.run(); len(f.find("osprey")) != 1 {
		t.Error("with no boundary declared a session with no recorded folder is not indexed")
	}
}

// A session kept from any boundary is kept from the index's folder too; a session inside the
// only boundary is kept from nothing.
func TestSearchIndexIsAProtectedPath(t *testing.T) {
	repo, _, _ := blockFixture(t)
	paths, err := protectedPaths()
	if err != nil || !slices.Contains(paths, resolveDir(searchDir())) {
		t.Fatalf("kept from a session outside: %q %v", paths, err)
	}
	settings, err := claudeBlockSettings("darwin", "", paths)
	if err != nil || !strings.Contains(settings, `"Read(/`+resolveDir(searchDir())+`/**)"`) {
		t.Fatalf("claude's rules: %s %v", settings, err)
	}
	if inside, err := protectedPaths(repo); err != nil || len(inside) != 0 {
		t.Fatalf("kept from a session inside the only boundary: %q %v", inside, err)
	}
}

// partyline's own sessions (a loop's builder, a job) are not conversations a person had.
func TestSearchLeavesOutPartylinesOwnSessions(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("own", searchClaudeSaid("user", filepath.Join(stateDir(), "loops", "x"), "2026-03-01T10:00:00Z", "build the heron"))
	if cov := f.run(); cov.Sessions != 0 || cov.InBoundary != 0 || len(f.rows()) != 0 {
		t.Fatalf("coverage: %+v rows %q", cov, f.rows())
	}
}

// Removed rows are still in the write-ahead log until it is folded in and cut. Every path that
// removes rows marks the log; a cut that a reader in mid-query prevents is tried again by the
// next run, until it works.
func TestSearchCutsTheLogAfterEveryRemoval(t *testing.T) {
	f, inside, outside := searchBoundaryFixture(t)
	f.run()
	// A reader in the middle of a query holds the log open across the purge.
	reader, err := searchOpenRead()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	held, err := reader.Query(`SELECT text FROM messages`)
	if err != nil || !held.Next() {
		t.Fatal("no reader", err)
	}
	if err := boundaryAdd(inside, map[string]string{"--engines": "claude"}, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
	marked := func() string {
		var v string
		db, _ := searchOpenRead()
		defer db.Close()
		_ = db.QueryRow(`SELECT value FROM meta WHERE key = ?`, searchCheckpointKey).Scan(&v)
		return v
	}
	if len(f.rows()) != 1 || marked() != "1" {
		t.Fatalf("with a reader holding the log: %d rows, mark %q", len(f.rows()), marked())
	}
	_ = held.Close()
	_ = reader.Close()
	if f.run(); marked() != "0" || strings.Contains(f.onDisk(), "zebrafinch") {
		t.Fatalf("after the reader left, the next run did not cut the log: mark %q", marked())
	}
	// The other paths that remove rows: a file rewritten, a session moved into the boundary by
	// a later line, a session deleted. None leaves its text in the files.
	f.claude("out1", searchClaudeSaid("user", outside, "2026-03-01T11:00:00Z", "the osprey replaces it"))
	if f.run(); strings.Contains(f.onDisk(), "heron") || len(f.find("osprey")) != 1 {
		t.Fatal("a rewritten file's old text is still in the index's files")
	}
	f.append(f.claudePath("out1"), searchClaudeSaid("user", inside, "2026-03-01T12:00:00Z", "inside now"))
	if f.run(); strings.Contains(f.onDisk(), "osprey") {
		t.Fatal("the text of a session that moved into a boundary is still in the index's files")
	}
}

// A set-aside copy of a damaged index cannot be purged row by row, so none exists while a
// boundary is declared: one that is there is removed by the next run, and a damaged index is
// then removed, not set aside.
func TestSearchKeepsNoSetAsideCopyWhileABoundaryIsDeclared(t *testing.T) {
	f, inside, _ := searchBoundaryFixture(t)
	f.run()
	declareBoundaries(t, open(inside)) // by hand: `boundary add` is not what removes it here
	if err := os.WriteFile(searchQuarantinePath(), []byte("zebrafinch"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.run()
	if _, err := os.Stat(searchQuarantinePath()); err == nil {
		t.Fatal("a set-aside copy outlived a run with a boundary declared")
	}
	searchFold(t)
	if err := os.WriteFile(searchIndexPath(), []byte(strings.Repeat("not sqlite zebrafinch ", 300)), 0o600); err != nil {
		t.Fatal(err)
	}
	cov := f.run()
	if _, err := os.Stat(searchQuarantinePath()); err == nil || cov.Indexed != 1 || strings.Contains(f.onDisk(), "zebrafinch") {
		t.Fatalf("a damaged index with a boundary declared: %+v", cov)
	}
}
