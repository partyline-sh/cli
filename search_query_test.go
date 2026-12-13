package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// What is typed is words and phrases, never query syntax: FTS5 operators, column filters and
// SQL are searched for as text or dropped, and no input is an error from SQLite.
func TestSearchInputIsNeverSyntax(t *testing.T) {
	for typed, want := range map[string]string{
		`heron deploy`:                    `"heron" "deploy"`,
		`"heron deploy" key`:              `"heron deploy" "key"`,
		`heron*`:                          `"heron*"`,
		`*`:                               ``,
		`heron NEAR deploy`:               `"heron" "NEAR" "deploy"`,
		`NEAR(heron deploy, 2)`:           `"NEAR(heron" "deploy," "2)"`,
		`heron OR deploy`:                 `"heron" "OR" "deploy"`,
		`heron AND NOT deploy`:            `"heron" "AND" "NOT" "deploy"`,
		`text:heron -deploy`:              `"text:heron" "-deploy"`,
		`"unclosed phrase here`:           `"unclosed phrase here"`,
		`he"ron`:                          `"he" "ron"`,
		`""`:                              ``,
		`" "`:                             ``,
		`'; DROP TABLE messages;--`:       `"DROP" "TABLE" "messages;--"`,
		`heron"; DELETE FROM sources; --`: `"heron" "; DELETE FROM sources; --"`,
		"heron\x00deploy":                 `"herondeploy"`,
		`^heron {a b} (c)`:                `"^heron" "{a" "b}" "(c)"`,
		`- + ( ) ^ : *`:                   ``,
	} {
		got, err := searchMatchExpr(typed, false)
		if (err != nil) != (want == "") || got != want {
			t.Errorf("%q became %q (%v), want %q", typed, got, err, want)
		}
	}
	if got, _ := searchMatchExpr(`heron dep`, true); got != `"heron" "dep"*` {
		t.Errorf("a box being typed into: %q", got)
	}
	if got, _ := searchMatchExpr(`"heron dep"`, true); got != `"heron dep"` {
		t.Errorf("a phrase is not a prefix: %q", got)
	}

	f := newSearchFixture(t)
	f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "rotate the heron deploy key near the vault"),
		searchClaudeSaid("assistant", "/work/proj", "2026-03-01T10:00:01Z", "the osprey is unrelated"))
	f.run()
	rows := len(f.rows())
	for typed, want := range map[string]int{
		`heron deploy`: 1, `"heron deploy"`: 1, `"deploy heron"`: 0, `heron osprey`: 0, `heron*`: 1, `her*`: 0,
		`heron NEAR vault`: 1, `heron OR nothing`: 0, `heron NOT osprey`: 0, `text:heron`: 0, `heron -vault`: 1,
		`'; DROP TABLE messages;--`: 0, `heron"; DELETE FROM sources; --`: 0, `NEAR(heron vault, 1)`: 0, `"heron deploy`: 1,
		`{heron}`: 1, `heron AND vault`: 0, `^heron`: 1,
	} {
		if got := len(f.find(typed)); got != want {
			t.Errorf("%q found %d sessions, want %d", typed, got, want)
		}
	}
	if len(f.rows()) != rows {
		t.Fatal("a query changed the index")
	}
	for _, typed := range []string{`*`, `""`, `- ( ) :`, ``} {
		db, _ := searchOpenRead()
		if _, err := searchSessions(t.Context(), db, searchQuery{Words: typed}, nil); err != errSearchNoWords {
			t.Errorf("%q: %v", typed, err)
		}
		_ = db.Close()
	}
}

// The session where the words are what a short message is about comes before one that mentions
// them in passing, a person's or the assistant's message before a command that names them, and
// a match is grouped under its session with the excerpt of the best one.
func TestSearchRanksAndGroups(t *testing.T) {
	f := newSearchFixture(t)
	filler := strings.Repeat("the build went on and the tests ran and nothing else of note happened. ", 30)
	f.claude("passing", searchClaudeSaid("user", "/work/a", "2026-03-01T10:00:00Z", filler+"somebody mentioned the heron once."+filler))
	f.claude("about",
		searchClaudeSaid("user", "/work/b", "2026-03-02T10:00:00Z", "the heron migration plan"),
		searchClaudeSaid("assistant", "/work/b", "2026-03-02T10:00:01Z", "The heron migration has three steps, and the heron cutover is last."),
		searchClaudeSaid("user", "/work/b", "2026-03-02T10:00:02Z", "start the heron cutover"))
	f.claude("command", searchClaudeTool("2026-03-03T10:00:00Z", "t1", "Bash", map[string]any{"command": "heron"}))
	f.codex("x1", "/work/c", searchCodexSaid("user", "2026-03-02T09:00:02Z", "nothing about birds"))
	f.run()
	hits := f.find("heron")
	if got := searchSessionsOf(hits); got != "claude:about claude:passing claude:command" {
		t.Fatalf("order: %s", got)
	}
	best := hits[0]
	if best.Matches != 3 || best.Folder != "/work/b" || best.Title != "start the heron cutover" || !strings.Contains(best.Excerpt, "heron") {
		t.Errorf("the best session: %+v", best)
	}
	for _, h := range hits {
		if len(h.Highlights) == 0 || len(h.Excerpt) > 400 || strings.ContainsAny(h.Excerpt, "\n\x01\x02") {
			t.Errorf("excerpt of %s: %q %v", h.Session, h.Excerpt, h.Highlights)
		}
		for _, hl := range h.Highlights {
			if !strings.EqualFold(h.Excerpt[hl[0]:hl[1]], "heron") {
				t.Errorf("highlight of %s is %q", h.Session, h.Excerpt[hl[0]:hl[1]])
			}
		}
	}
	// Stemming: the word as typed finds its other forms.
	if got := searchSessionsOf(f.find("migrations")); got != "claude:about" {
		t.Errorf("a plural found %q", got)
	}
	if got := f.query(searchQuery{Words: "heron", Limit: 1}); len(got) != 1 || got[0].Session != "about" {
		t.Errorf("--limit 1: %s", searchSessionsOf(got))
	}
	// The filters.
	for name, c := range map[string]struct {
		q    searchQuery
		want string
	}{
		"engine":        {searchQuery{Words: "birds", Engine: "codex"}, "codex:x1"},
		"other engine":  {searchQuery{Words: "birds", Engine: "claude"}, ""},
		"project":       {searchQuery{Words: "heron", Project: "/work/b"}, "claude:about"},
		"project above": {searchQuery{Words: "heron", Project: "/work"}, "claude:about claude:passing"},
		"project like":  {searchQuery{Words: "heron", Project: "/work/%"}, ""},
		"since":         {searchQuery{Words: "heron", Since: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)}, "claude:about claude:command"},
		"until":         {searchQuery{Words: "heron", Until: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)}, "claude:passing"},
	} {
		if got := searchSessionsOf(f.query(c.q)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestSearchArguments(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prev := searchNow
	searchNow = func() time.Time { return time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local) }
	defer func() { searchNow = prev }()
	q, mode, err := searchArgs([]string{"heron", "--engine=codex", "deploy", "--limit", "3", "--since", "7d", "--until", "2026-03-09", "--project", "/work/b", "--json"})
	want := searchQuery{Words: "heron deploy", Engine: "codex", Project: "/work/b", Limit: 3,
		Since: time.Date(2026, 3, 3, 12, 0, 0, 0, time.Local), Until: time.Date(2026, 3, 10, 0, 0, 0, 0, time.Local)}
	if err != nil || !mode.json || mode.reindex || !reflect.DeepEqual(q, want) {
		t.Fatalf("%+v %+v %v", q, mode, err)
	}
	if q, _, err := searchArgs([]string{"--", "--json", "x"}); err != nil || q.Words != "--json x" {
		t.Errorf("after --: %+v %v", q, err)
	}
	if _, mode, err := searchArgs([]string{"--reindex"}); err != nil || !mode.reindex {
		t.Errorf("--reindex alone: %v", err)
	}
	for _, bad := range [][]string{{}, {"*"}, {"x", "--engine", "gemini"}, {"x", "--limit", "0"}, {"x", "--since", "soon"}, {"x", "--nope"}, {"x", "--limit"}} {
		if _, _, err := searchArgs(bad); err == nil || !strings.Contains(err.Error(), "usage: ptln search") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// `ptln search --json`: the report's shape, and the text form of the same report.
func TestSearchReportShapeAndText(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1",
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "how do we rotate the heron\tdeploy key\x1b[31m today"),
		searchClaudeSaid("assistant", "/work/proj", "2026-03-01T10:00:05Z", "in the vault"))
	rep, err := searchBuild(searchQuery{Words: "heron", Limit: 10}, searchMode{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rep)
	var shape map[string]any
	_ = json.Unmarshal(b, &shape)
	keys := func(m map[string]any) string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	if got := keys(shape); got != "index query results" {
		t.Errorf("report keys: %s", got)
	}
	if got := keys(shape["results"].([]any)[0].(map[string]any)); got != "at engine excerpt folder highlights last_active matches role score session title" {
		t.Errorf("result keys: %s", got)
	}
	if got := keys(shape["index"].(map[string]any)); got != "engines_indexed engines_not_indexed sessions sessions_in_a_boundary sessions_indexed sessions_pending state" {
		t.Errorf("index keys: %s", got)
	}
	if empty, _ := searchBuild(searchQuery{Words: "nothing-says-this", Limit: 10}, searchMode{}); searchJSON(empty.Results) != "[]" {
		t.Error("no results is not an empty list")
	}

	var plain, colour strings.Builder
	searchPrint(&plain, rep, false)
	searchPrint(&colour, rep, true)
	for _, want := range []string{"1 session for heron, best match first:", "claude   ", "/work/proj", "rotate the [heron] deploy key", "user, ", "1 matching message", "ptln llms c1"} {
		if !strings.Contains(plain.String(), want) {
			t.Errorf("the text form lacks %q:\n%s", want, plain.String())
		}
	}
	if strings.Contains(plain.String(), "\x1b") || !strings.Contains(colour.String(), "\x1b[1mheron\x1b[22m") || strings.Contains(colour.String(), "\x1b[31m") {
		t.Errorf("escapes: plain %q colour %q", plain.String(), colour.String())
	}
	var none strings.Builder
	searchPrint(&none, searchReport{Query: "x", Index: searchCoverage{Pending: 2, Engines: searchEngines, NotIndexed: searchNotIndexed}}, false)
	if got := none.String(); !strings.Contains(got, "No saved conversation matches x.") || !strings.Contains(got, "still indexing: 2 sessions pending") || !strings.Contains(got, "Not indexed: gemini, antigravity, goose, llm.") {
		t.Errorf("no results: %s", got)
	}

	// --reindex throws the index away and reads everything again.
	if err := os.WriteFile(filepath.Join(searchDir(), "sessions.sqlite.corrupt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := searchBuild(searchQuery{}, searchMode{reindex: true})
	if _, gone := os.Stat(searchQuarantinePath()); err != nil || again.Index.Indexed != 1 || len(f.find("heron")) != 1 || gone == nil {
		t.Fatalf("--reindex: %+v %v", again, err)
	}
}
