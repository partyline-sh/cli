package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The SQLite driver this repository uses (modernc.org/sqlite, no cgo) has FTS5 compiled in on
// every system the tests run on. Without it the index could not be built as it is.
func TestSearchDriverHasFTS5(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "probe.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`CREATE VIRTUAL TABLE probe USING fts5(text, tokenize='porter unicode61 remove_diacritics 2')`,
		`INSERT INTO probe(probe, rank) VALUES ('secure-delete', 1)`,
		`INSERT INTO probe VALUES ('rotating the deploy keys')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM probe WHERE probe MATCH ?`, `"rotate" "key"`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("matched %d rows: %v", n, err)
	}
}

// Each engine's conversations are read: what a person and the assistant said, and for a tool
// call its name and the head of its command or path. Tool output, a written file's contents
// and the engines' own preambles are not.
func TestSearchIndexesEachEngine(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "How do we rotate the heron deploy key?"),
		searchClaudeSaid("assistant", "/work/proj", "2026-03-01T10:00:05Z", "Rotate it in the vault first."),
		searchClaudeTool("2026-03-01T10:00:06Z", "t1", "Bash", map[string]any{"command": "vault rotate heron\necho second-line-of-command"}),
		searchClaudeResult("2026-03-01T10:00:07Z", "t1", "OUTPUTBODY-claude rotated ok"),
		searchClaudeTool("2026-03-01T10:00:08Z", "t2", "Write", map[string]any{"file_path": "/work/proj/keys.md", "content": "FILECONTENT-claude"}),
		searchClaudeTool("2026-03-01T10:00:09Z", "t3", "mcp__notes__save", map[string]any{"body": "FILECONTENT-mcp", "name": "n"}),
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:10Z", "This session is being continued from a previous conversation. PREAMBLE-claude"),
	)
	f.codex("x1", "/work/other", append([]string{
		searchCodexSaid("user", "2026-03-02T09:00:01Z", "<environment_context>PREAMBLE-codex</environment_context>"),
		searchCodexSaid("user", "2026-03-02T09:00:02Z", "Why is the osprey migration slow?"),
		searchCodexSaid("assistant", "2026-03-02T09:00:03Z", "The index is missing."),
	}, append(searchCodexCall("2026-03-02T09:00:04Z", "k1", "shell", `{"command":["psql","-c","explain"]}`, "OUTPUTBODY-codex seq scan"),
		searchCodexCall("2026-03-02T09:00:05Z", "k2", "apply_patch", `{"input":"*** Begin Patch\nFILECONTENT-codex"}`, "ok")...)...)...)
	sqliteFixture(t, opencodeDB(f.home), append(append(append([]string{}, ocSchemaV1...), ocSchemaV2...),
		`INSERT INTO session_v2 VALUES ('o2', NULL, '/work/third', 'Kestrel cache', 1, 1772400000000, NULL)`,
		ocMessage("o2", "m1", "user", 1, map[string]any{"text": "Should the kestrel cache expire?"}),
		ocMessage("o2", "m2", "assistant", 2, map[string]any{}),
		ocPartRow("o2", "m2", 0, "text", map[string]any{"text": "Yes, after an hour."}),
		ocPartRow("o2", "m2", 1, "tool", ocTool("read", "completed", map[string]any{"filePath": "/work/third/cache.go"})),
		`INSERT INTO session_v2 VALUES ('sub', 'o2', '/work/third', 'a subagent', 1, 1772400000000, NULL)`,
		ocMessage("sub", "m9", "user", 1, map[string]any{"text": "SUBAGENT-opencode"}),
		`INSERT INTO session VALUES ('o1', NULL, '/work/fourth', 'New session - 2026', 1, 1772300000000, NULL)`,
	)...)
	ocExec(t, f.home, ocOldMessage("o1", "old1", "user", 1772300000000, map[string]any{"type": "text", "text": "Where is the plover config?"})...)

	cov := f.run()
	if cov.State != "complete" || cov.Sessions != 4 || cov.Indexed != 4 || cov.Pending != 0 {
		t.Fatalf("coverage: %+v", cov)
	}
	for words, want := range map[string]string{
		"heron deploy":   "claude:c1",
		"vault rotate":   "claude:c1", // the command's first line
		"keys.md":        "claude:c1", // a written file's path
		"osprey":         "codex:x1",
		"psql":           "codex:x1",
		"kestrel expire": "opencode:o2",
		"cache.go":       "opencode:o2",
		"plover":         "opencode:o1",
	} {
		if got := searchSessionsOf(f.find(words)); got != want {
			t.Errorf("%q found %q, want %q", words, got, want)
		}
	}
	all := strings.Join(f.rows(), "\n") + f.onDisk()
	for _, never := range []string{"OUTPUTBODY", "FILECONTENT", "PREAMBLE", "SUBAGENT", "second-line-of-command", "tool output that never leaves the store"} {
		if strings.Contains(all, never) {
			t.Errorf("the index holds %q", never)
		}
	}
	for _, row := range f.rows() {
		if strings.Contains(row, "mcp__notes__save") && !strings.HasSuffix(row, "tool: mcp__notes__save") {
			t.Errorf("a tool that is not on the list is indexed with more than its name: %q", row)
		}
	}
	hits := f.find("plover")
	if len(hits) != 1 || hits[0].Title != "Where is the plover config?" || hits[0].Folder != "/work/fourth" || hits[0].Role != "user" {
		t.Errorf("an unnamed opencode session: %+v", hits)
	}
	if hits := f.find("heron"); len(hits) != 1 || !hits[0].At.Equal(time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)) || hits[0].Folder != "/work/proj" {
		t.Errorf("a claude match's time and folder: %+v", hits)
	}
	if info, err := os.Stat(searchIndexPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the index file's mode: %v %v", info, err)
	}
	if info, err := os.Stat(searchDir()); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the index folder's mode: %v %v", info, err)
	}
}

// A second run reads only what was appended: the rows already there keep their ids, and a run
// with nothing new writes nothing.
func TestSearchReadsOnlyWhatIsNew(t *testing.T) {
	f := newSearchFixture(t)
	path := f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "first question about the heron"),
		searchClaudeSaid("assistant", "/work/proj", "2026-03-01T10:00:05Z", "first answer"))
	f.run()
	before := f.rows()
	if len(before) != 2 {
		t.Fatalf("rows: %q", before)
	}
	written := f.written()
	f.run()
	if f.written() != written {
		t.Errorf("a run with nothing new wrote to the index:\n%s\n%s", written, f.written())
	}

	// A line still being written is not read until it ends.
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	half := searchClaudeSaid("user", "/work/proj", "2026-03-01T10:01:00Z", "second question about the osprey")
	_, _ = file.WriteString(half[:40])
	f.run()
	if got := f.rows(); len(got) != 2 {
		t.Fatalf("a half-written line was read: %q", got)
	}
	_, _ = file.WriteString(half[40:] + "\n")
	_ = file.Close()
	if cov := f.run(); cov.Pending != 0 {
		t.Fatalf("coverage: %+v", cov)
	}
	after := f.rows()
	if len(after) != 3 || after[0] != before[0] || after[1] != before[1] || !strings.Contains(after[2], "osprey") {
		t.Fatalf("after an append: %q", after)
	}

	// The file replaced by another conversation: the old rows go, the new ones are read.
	f.claude("c1", searchClaudeSaid("user", "/work/proj", "2026-03-01T11:00:00Z", "a different conversation about the kestrel"))
	f.run()
	if got := f.rows(); len(got) != 1 || !strings.Contains(got[0], "kestrel") {
		t.Fatalf("after the file was rewritten: %q", got)
	}
	// The session deleted: nothing of it stays.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if cov := f.run(); len(f.rows()) != 0 || cov.Sessions != 0 || strings.Contains(f.onDisk(), "kestrel") {
		t.Fatalf("after the session was deleted: %q %+v", f.rows(), cov)
	}
}

// An opencode session is read again when a message is added or rewritten, and only that session.
func TestSearchRereadsAChangedOpencodeSession(t *testing.T) {
	f := newSearchFixture(t)
	sqliteFixture(t, opencodeDB(f.home), append(append([]string{}, ocSchemaV2...),
		`INSERT INTO session_v2 VALUES ('a', NULL, '/work/a', 'A', 1, 1000, NULL)`,
		`INSERT INTO session_v2 VALUES ('b', NULL, '/work/b', 'B', 1, 1000, NULL)`,
		ocMessage("a", "a1", "user", 1, map[string]any{"text": "about the heron"}),
		ocMessage("b", "b1", "user", 1, map[string]any{"text": "about the osprey"}),
	)...)
	f.run()
	before := f.rows()
	ocExec(t, f.home, ocMessage("b", "b2", "user", 2, map[string]any{"text": "and the kestrel"}),
		`UPDATE session_message SET data = '{"text":"about the plover"}', time_updated = 5000 WHERE id = 'b1'`)
	f.run()
	after := f.rows()
	if len(before) != 2 || len(after) != 3 {
		t.Fatalf("rows before %q after %q", before, after)
	}
	kept := false
	for _, row := range after {
		kept = kept || row == before[0] || row == before[1]
	}
	if !kept || searchSessionsOf(f.find("osprey")) != "" || searchSessionsOf(f.find("plover")) != "opencode:b" || searchSessionsOf(f.find("kestrel")) != "opencode:b" || searchSessionsOf(f.find("heron")) != "opencode:a" {
		t.Fatalf("after a change to one session: %q", after)
	}
}

// A run that is out of time says how far it got, and the next one goes on from there.
func TestSearchRunStopsAtItsBudgetAndResumes(t *testing.T) {
	f := newSearchFixture(t)
	old := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	for i, name := range []string{"c1", "c2", "c3"} {
		path := f.claude(name, searchClaudeSaid("user", "/work/proj", "2026-01-05T10:00:00Z", "the heron in "+name))
		at := old.Add(time.Duration(i) * 24 * time.Hour)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	cov, ran, err := searchRun(0, true)
	if err != nil || !ran || cov.State != "still indexing" || cov.Pending != 3 || cov.Indexed != 0 || cov.Sessions != 3 || cov.BackTo == nil || !cov.BackTo.Equal(old.Add(48*time.Hour)) {
		t.Fatalf("a run with no time: %+v %v", cov, err)
	}
	if line := searchCoverageLine(cov); !strings.Contains(line, "still indexing: indexed back to "+cov.BackTo.Local().Format("2006-01-02")+"; 3 sessions pending") {
		t.Errorf("coverage line: %q", line)
	}
	if cov := f.run(); cov.State != "complete" || cov.Indexed != 3 || len(f.find("heron")) != 3 || searchCoverageLine(cov) != "" {
		t.Fatalf("the next run: %+v", cov)
	}
}

// One line far longer than a chunk does not stop the file being read.
func TestSearchReadsPastALongLine(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "before the heron"),
		searchClaudeResult("2026-03-01T10:00:01Z", "t1", strings.Repeat("x", searchChunk+searchChunk/2)),
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:02Z", "after the osprey"))
	if cov := f.run(); cov.Pending != 0 || len(f.rows()) != 2 || len(f.find("osprey")) != 1 {
		t.Fatalf("%+v %d rows", cov, len(f.rows()))
	}
}

// Credentials are redacted before the text is stored and before it is cut, the words around
// them stay findable, and a message is cut to its cap.
func TestSearchRedactsAndCaps(t *testing.T) {
	f := newSearchFixture(t)
	shape := "sk-" + strings.Repeat("a1B2", 6)
	long := "curl " + strings.Repeat("x", searchTargetCap-30) + " --token ZZtokenvalueZZ9 https://example.com"
	f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "use "+shape+" for the heron\nthe password: hunter2-osprey is old\ntoken is plovervalue99 for staging"),
		searchClaudeSaid("assistant", "/work/proj", "2026-03-01T10:00:01Z", strings.Repeat("kestrel ", 2000)+"plover"),
		searchClaudeTool("2026-03-01T10:00:02Z", "t1", "Bash", map[string]any{"command": "curl -H 'X: " + shape + "' https://example.com"}),
		searchClaudeTool("2026-03-01T10:00:03Z", "t2", "Bash", map[string]any{"command": long}))
	f.run()
	all := strings.Join(f.rows(), "\n") + f.onDisk()
	for _, never := range []string{shape, "hunter2", "plovervalue99", "ZZtokenvalueZZ9", "ZZtoken"} {
		if strings.Contains(all, never) {
			t.Errorf("%q reached the index", never)
		}
	}
	// The line a credential was on is still found by its other words.
	for words, want := range map[string]int{"heron": 1, "password old": 1, "token staging": 1, "kestrel": 1, "plover": 0, "curl": 1} {
		if got := len(f.find(words)); got != want {
			t.Errorf("%q found %d sessions, want %d", words, got, want)
		}
	}
	for _, row := range f.rows() {
		if len(row) > searchTextCap+64 {
			t.Errorf("a row of %d bytes", len(row))
		}
	}
}

// An index that is not a database is set aside and an empty one is built in its place.
func TestSearchRecoversFromACorruptIndex(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1", searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "about the heron"))
	f.run()
	for name, damage := range map[string]func(path string){
		"not a database": func(path string) { _ = os.WriteFile(path, []byte(strings.Repeat("this is not sqlite ", 400)), 0o600) },
		"damaged pages": func(path string) {
			b, _ := os.ReadFile(path)
			for i := 4096; i < len(b); i++ {
				b[i] = 0xA5
			}
			_ = os.WriteFile(path, b, 0o600)
		},
		"another version": func(path string) {
			db, _ := sql.Open("sqlite", searchDSN(path, "rw"))
			_, _ = db.Exec(`UPDATE meta SET value = '0' WHERE key = 'schema'`)
			_ = db.Close()
		},
	} {
		searchFold(t)
		_ = os.Remove(searchQuarantinePath())
		damage(searchIndexPath())
		if _, err := searchOpenRead(); err == nil && name != "damaged pages" {
			t.Errorf("%s: a query opened it", name)
		}
		cov, _, err := searchRun(time.Minute, true)
		if err == nil && cov.Indexed != 1 { // damage found part way: this run set it aside, the next rebuilds
			cov, _, err = searchRun(time.Minute, true)
		}
		if err != nil || cov.Indexed != 1 || len(f.find("heron")) != 1 {
			t.Fatalf("%s: %+v %v", name, cov, err)
		}
		_, quarantined := os.Stat(searchQuarantinePath())
		if want := name != "another version"; (quarantined == nil) != want {
			t.Errorf("%s: set aside = %v", name, quarantined == nil)
		}
	}
	// Deleting the folder loses nothing.
	if err := os.RemoveAll(searchDir()); err != nil {
		t.Fatal(err)
	}
	if cov := f.run(); cov.Indexed != 1 || len(f.find("heron")) != 1 {
		t.Fatalf("after the folder was deleted: %+v", cov)
	}
}

// searchFold folds the index's write-ahead log into its file, for a test that then damages the file.
func searchFold(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", searchDSN(searchIndexPath(), "rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
}

// The watcher's run is the same run, and sets when the next one may start.
func TestSearchWatcherRun(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1", searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "about the heron"))
	defer searchWatchNext.Store(searchWatchNext.Load())
	searchWatchBusy.Store(true)
	searchWatchRun()
	if searchWatchBusy.Load() || len(f.find("heron")) != 1 || time.Until(time.Unix(0, searchWatchNext.Load())) < searchWatchIdle-time.Second {
		t.Fatal("the watcher's run did not index, or did not wait before the next")
	}
}
