package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each feature that is off inside a boundary is off too where membership cannot be answered:
// the boundaries file unreadable with no last good list, or a repository carrying a marker whose
// policy is not in the file. Nothing is started and nothing is sent.

// unknownState makes the boundary state of a folder unknown in one of two ways and returns it.
func unknownState(t *testing.T, kind, inside, outside string) string {
	t.Helper()
	switch kind {
	case "unreadable policy":
		if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(boundariesListPath())
		return inside
	case "marker without policy":
		if err := writeBoundaryMarker(filepath.Join(outside, ".git"), newBoundaryID()); err != nil {
			t.Fatal(err)
		}
		return outside
	}
	t.Fatal("unknown kind", kind)
	return ""
}

func TestUnknownBoundaryStateTurnsEachFeatureOff(t *testing.T) {
	for _, kind := range []string{"unreadable policy", "marker without policy"} {
		t.Run(kind, func(t *testing.T) {
			t.Run("memory", func(t *testing.T) {
				inside, outside := offFixture(t)
				offFact(t, outside, "The importer rejects files with a byte-order mark.")
				dir := unknownState(t, kind, inside, outside)
				if _, err := boundaryFor(dir); err == nil {
					t.Fatal("fixture: the state is known")
				}
				ran := standInEngines(t)
				if !captureOff(dir) || captureDistil(dir, "a transcript") != nil {
					t.Error("memory was captured")
				}
				if _, err := generateOverview(dir, ""); err == nil {
					t.Error("the overview was written")
				}
				if got := memoryRefresh("s-unknown", dir); got != "" {
					t.Errorf("memory was handed to a session: %q", got)
				}
				if _, err := writeMemoryMap(dir); err == nil {
					t.Error("the memory map was written")
				}
				if got := ran(); len(got) != 0 {
					t.Errorf("an engine was started: %v", got)
				}
			})
			t.Run("chat", func(t *testing.T) {
				inside, outside, here := offChatRoom(t)
				post(t, chatMessage{From: "you", Name: "you", Text: "which runtime should the pilot use?"})
				dir := unknownState(t, kind, inside, outside)
				key := map[string]string{inside: "k-in", outside: "k-out"}[dir]
				here(dir)
				if err := chatSendFrom([]string{key}, "the schema is in db/schema.sql"); err == nil {
					t.Error("a session whose boundary is unknown sent to the room")
				}
				if got := chatReadFor([]string{key}); strings.Contains(got, "which runtime") {
					t.Errorf("the room was delivered: %q", got)
				}
				if got := stop(t, key, listening); got != "" {
					t.Errorf("the Stop hook handed it the room: %q", got)
				}
				for _, m := range readChat() {
					if m.From == key {
						t.Errorf("posted: %+v", m)
					}
				}
			})
			t.Run("the outside dispute service", func(t *testing.T) {
				inside, outside := offFixture(t)
				dir := unknownState(t, kind, inside, outside)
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
				if observation := observeJev(context.Background(), &loopRun{Repo: dir, Config: &loopConfig{Jev: true}}, "tree", jevTestFinding("tree")); observation != nil || asked != 0 {
					t.Errorf("the dispute was sent: %v, asked %d", observation, asked)
				}
			})
			t.Run("Slack", func(t *testing.T) {
				inside, outside := offFixture(t)
				dir := unknownState(t, kind, inside, outside)
				r, run, messages := notifyFixture(t, "")
				jobsTestOK(t, writeJobsJSON(filepath.Join(r.store.Dir(run.JobID, run.ID), "launch.json"), jobsLaunch{Repo: dir}))
				err := r.deliverNotification(context.Background(), run.ID, false)
				got, e := r.store.Get(run.JobID, run.ID)
				jobsTestOK(t, e)
				if err != nil || got.Notify.Status != "skipped" || len(*messages) != 0 {
					t.Errorf("posted to Slack: %v, %s, %d posted", err, got.Notify.Status, len(*messages))
				}
			})
		})
	}
}
