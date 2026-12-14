package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Memory typed by hand in a boundary: the repository's own memory folder works; a shared
// project's memory, which lives outside the repository and is committed, pushed and handed to
// other repositories' sessions, is not read, written or synced; and a session outside is never
// handed a fact whose source is the boundary's repository.
func TestMemoryByHandStaysInsideABoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bound := func(name string) string {
		repo := resolveDir(initRepo(t))
		gitIn(t, repo, "remote", "add", "origin", "https://git.example.test/acme/"+name+".git")
		if err := os.WriteFile(filepath.Join(repo, ".partyline.json"), []byte(`{"project":"shared"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		return repo
	}
	inner, outer := bound("inner"), bound("outer")
	project := projectWorkspaceDir("shared")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	pf := projectFile{Label: "shared"}
	for _, name := range []string{"inner", "outer"} {
		pf.Repos = append(pf.Repos, struct {
			Name   string `json:"name"`
			Remote string `json:"remote"`
			Note   string `json:"note,omitempty"`
		}{Name: name, Remote: "https://git.example.test/acme/" + name + ".git"})
	}
	if err := saveProjectFile(project, pf); err != nil {
		t.Fatal(err)
	}
	shared := func(repo, body string, at time.Time) {
		t.Helper()
		if _, err := writeFact(project, fact{Kind: "gotcha", By: "T", At: at, Repo: repo, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	projectFiles := func() int { e, _ := os.ReadDir(memoryDir(project)); return len(e) }
	now := time.Now()
	shared("inner", "The inner service signs requests with a rotating key.", now.Add(-time.Hour))
	shared("outer", "The outer service retries twice.", now.Add(-time.Hour))

	// Before the boundary both repositories use the shared memory.
	if ws, ok := projectForDir(inner); !ok || ws.Dir != project {
		t.Fatalf("before the boundary: %v %v", ws, ok)
	}
	declareBoundaries(t, boundary{Path: inner, Engines: []string{"claude"}, Models: []string{"acme/secure-*"}})

	// Inside: no shared project, for any path that asks (the commands, the hooks, the status line).
	if ws, ok := projectForDir(filepath.Join(inner)); ok {
		t.Fatalf("a folder in a boundary still resolves to the shared project %s", ws.Dir)
	}
	_, decided, err := memoryStoreInBoundary(inner)
	want := "not using this repository's shared project memory: " + inner + " is in the boundary " + inner + ", and memory kept outside the repository is off inside a boundary. To keep memory in the repository itself, create " + filepath.Join(inner, "memory") + ". `ptln boundary check " + inner + "` shows the boundary"
	if !decided || err == nil || err.Error() != want {
		t.Fatalf("memory by hand in a bound repository:\n got %v\nwant %s", err, want)
	}
	for _, what := range []string{"harvesting this repository's commits into shared memory", "proposing a fact to shared memory"} {
		wantErr(t, what, memorySideRepoOff(what, inner), "not "+what+": "+inner+" is in the boundary "+inner+", and memory kept outside the repository is off inside a boundary. `ptln boundary check "+inner+"` shows the boundary")
	}
	// With a memory folder of its own, the repository's memory works by hand and stays in it.
	before := projectFiles()
	if _, err := writeFact(inner, fact{Kind: "decision", By: "T", At: now, Body: "Requests are signed in the gateway."}); err != nil {
		t.Fatal(err)
	}
	ws, decided, err := memoryStoreInBoundary(filepath.Join(inner, "memory"))
	if err != nil || !decided || ws.Dir != inner || !ws.repoLocal || projectFiles() != before {
		t.Fatalf("repository-local memory in a boundary: %+v %v %v; the project has %d files, had %d", ws, decided, err, projectFiles(), before)
	}
	if err := memorySync(ws.Dir, "memory: sync"); err != nil {
		t.Fatalf("sync of repository-local memory is nothing to do: %v", err)
	}
	if _, decided, err := memoryStoreInBoundary(outer); decided || err != nil {
		t.Fatalf("outside a boundary the usual rule decides: %v %v", decided, err)
	}

	// A session in the project's other repository is handed the outer fact and never the inner one,
	// though both are in the shared memory, and the inner one was written before the boundary.
	memoryRefresh("s-out", outer)
	shared("inner", "The inner signing key lives in the vault.", now.Add(time.Minute))
	shared("outer", "The outer queue is drained nightly.", now.Add(time.Minute))
	got := memoryRefresh("s-out", outer)
	if !strings.Contains(got, "drained nightly") || strings.Contains(got, "signing key") || strings.Contains(got, "rotating key") {
		t.Fatalf("handed to a session outside the boundary:\n%s", got)
	}

	// Unknown: with the boundaries file unreadable nothing is used and nothing is handed over.
	// (unreadable, and no list of what it declared survives: every folder may be in a boundary).
	if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boundariesListPath(), []byte("?"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, decided, err := memoryStoreInBoundary(outer); !decided || err == nil {
		t.Errorf("memory by hand with the boundaries unreadable: %v %v", decided, err)
	}
	if _, ok := projectForDir(outer); ok {
		t.Error("the shared project was used with the boundaries unreadable")
	}
	if facts := factsForOutside(&projectWorkspace{Label: "shared", Dir: project}, []fact{{Repo: "outer", Body: "x"}}); facts != nil {
		t.Errorf("facts handed over with the boundaries unreadable: %v", facts)
	}
}
