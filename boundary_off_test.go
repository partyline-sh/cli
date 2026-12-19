package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// offFixture is two repositories with one commit each, in a fresh home: inside is declared a
// boundary that lists claude and every model, so nothing here is refused by the launch rule and
// each feature is seen to be off on its own account; outside is not in any boundary.
func offFixture(t *testing.T) (inside, outside string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	// While a boundary exists a claude run outside it carries the read block, which was measured
	// on macOS only and is refused elsewhere (boundary_block.go). "Still works outside a boundary"
	// is therefore asked as on the measured system, whatever system the test runs on.
	prevOS := readBlockOS
	readBlockOS = "darwin"
	t.Cleanup(func() { readBlockOS = prevOS })
	repo := func() string {
		dir := resolveDir(initRepo(t))
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# An example\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "-q", "-m", "init")
		return dir
	}
	inside, outside = repo(), repo()
	declareBoundaries(t, boundary{Path: inside, Engines: []string{"claude"}, Models: []string{"*"}})
	return inside, outside
}

// offRule is the refusal every switched-off feature gives: what, the rule, the command.
func offRule(what, dir, feature string) string {
	return "not " + what + ": " + dir + " is in the boundary " + dir + ", and " + feature + " is off inside a boundary. `ptln boundary check " + dir + "` shows the boundary"
}

func offFact(t *testing.T, repo, body string) {
	t.Helper()
	if _, err := writeFact(repo, fact{Kind: "gotcha", By: "T", At: time.Now(), Body: body}); err != nil {
		t.Fatal(err)
	}
}

// Inside a boundary Partyline's own features that send a repository's text to a model or to
// another session do nothing; outside one each still works. No engine and no model is started:
// claude is a stand-in that only records that it ran.
func TestBoundaryTurnsOffEverythingThatSendsText(t *testing.T) {
	t.Run("memory capture", func(t *testing.T) {
		inside, outside := offFixture(t)
		ran := standInEngines(t)
		if !captureOff(inside) || captureOff(outside) {
			t.Fatalf("capture off: inside %v, outside %v", captureOff(inside), captureOff(outside))
		}
		if facts := captureDistil(inside, "a transcript"); facts != nil || len(ran()) != 0 {
			t.Fatalf("capture in a boundary: facts %v, started %v", facts, ran())
		}
		captureDistil(outside, "a transcript")
		if got := ran(); len(got) != 1 || got[0] != "claude" {
			t.Fatalf("capture outside a boundary did not reach its distiller: %v", got)
		}
	})
	t.Run("memory overview", func(t *testing.T) {
		inside, outside := offFixture(t)
		ran := standInEngines(t)
		_, err := generateOverview(inside, "")
		wantErr(t, "overview in a boundary", err, offRule("writing the overview", inside, "the memory overview"))
		if got := ran(); len(got) != 0 {
			t.Fatalf("the overview started %v in a boundary", got)
		}
		if _, err := generateOverview(outside, ""); err == nil || err.Error() != "claude returned no overview" || len(ran()) != 1 {
			t.Fatalf("overview outside a boundary: %v, started %v", err, ran())
		}
	})
	t.Run("memory offer and per-prompt hook", func(t *testing.T) {
		inside, outside := offFixture(t)
		if got := memoryRefresh("s-in", inside); got != "" {
			t.Fatalf("a session in a boundary was offered memory: %q", got)
		}
		if _, err := os.Stat(memoryOfferMarker(inside)); err == nil {
			t.Error("the offer was marked as made in a boundary")
		}
		if got := memoryRefresh("s-out", outside); !strings.Contains(got, "ptln memory build") {
			t.Fatalf("outside a boundary the first turn carries the offer, got %q", got)
		}
		// With memory in both: the first turn marks what exists, the next one hands over what is new.
		offFact(t, inside, "The importer rejects files with a byte-order mark.")
		offFact(t, outside, "The importer rejects files with a byte-order mark.")
		memoryRefresh("s-in", inside)
		memoryRefresh("s-out", outside)
		if !loadSeen("s-in").LastAt.IsZero() || loadSeen("s-out").LastAt.IsZero() {
			t.Fatalf("seen marks: inside %v, outside %v", loadSeen("s-in"), loadSeen("s-out"))
		}
		for _, repo := range []string{inside, outside} {
			if _, err := writeFact(repo, fact{Kind: "decision", By: "T", At: time.Now().Add(time.Minute), Body: "Exports are written as UTF-8 without a mark."}); err != nil {
				t.Fatal(err)
			}
		}
		if got := memoryRefresh("s-in", inside); got != "" {
			t.Errorf("a session in a boundary was handed memory: %q", got)
		}
		if got := memoryRefresh("s-out", outside); !strings.Contains(got, "Exports are written as UTF-8") {
			t.Errorf("outside a boundary the new fact is handed over, got %q", got)
		}
	})
	t.Run("memory map", func(t *testing.T) {
		inside, outside := offFixture(t)
		offFact(t, inside, "The importer rejects files with a byte-order mark.")
		offFact(t, outside, "The importer rejects files with a byte-order mark.")
		_, err := writeMemoryMap(inside)
		wantErr(t, "map in a boundary", err, offRule("writing the memory map", inside, "the memory map"))
		if _, err := os.Stat(filepath.Join(inside, "AGENTS.md")); err == nil {
			t.Error("the map was written into a repository in a boundary")
		}
		if files, err := writeMemoryMap(outside); err != nil || len(files) != 1 || !strings.Contains(readFile(t, filepath.Join(outside, "AGENTS.md")), "byte-order mark") {
			t.Errorf("map outside a boundary: %v, %v", files, err)
		}
	})
	t.Run("chat: adding a session", offChatAdd)
	t.Run("chat: sending", offChatSend)
	t.Run("chat: delivering", offChatDeliver)
	t.Run("the outside dispute service", func(t *testing.T) {
		inside, outside := offFixture(t)
		asked := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			asked++
			_, _ = w.Write([]byte(`{"answers":{"occurs":{"type":"noul","noul":0.25}}}`))
		}))
		defer srv.Close()
		prev := jevEndpoint
		jevEndpoint = srv.URL
		defer func() { jevEndpoint = prev }()
		if err := saveJevKey("a-key"); err != nil {
			t.Fatal(err)
		}
		finding := jevTestFinding("tree")
		if observation := observeJev(context.Background(), &loopRun{Repo: inside, Config: &loopConfig{Jev: true}}, "tree", finding); observation != nil || asked != 0 {
			t.Fatalf("a dispute in a boundary was sent out: %v, asked %d", observation, asked)
		}
		if observation := observeJev(context.Background(), &loopRun{Repo: outside, Config: &loopConfig{Jev: true}}, "tree", finding); observation == nil || observation.Scores["occurs"] != 0.25 || asked != 1 {
			t.Fatalf("a dispute outside a boundary: %v, asked %d", observation, asked)
		}
	})
	t.Run("Slack delivery", offSlack)
	t.Run("turning a session on for the phone", offPhone)
}
