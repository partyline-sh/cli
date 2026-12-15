package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The cached answer is never a stale "outside": a boundary declared in the file, or arriving as
// a marker, is seen by the very next call; and an answer that could not be given is asked again
// every time, never served as known.
func TestBoundaryCacheSeesADeclarationAtOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, other := jobsTestRepo(t), jobsTestRepo(t)
	asked := 0
	prev := boundaryAsk
	boundaryAsk = func(dir string) (*boundary, error) { asked++; return boundaryFor(dir) }
	t.Cleanup(func() { boundaryAsk = prev })
	ask := func(dir string) (*boundary, error) { t.Helper(); return boundaryForCached(dir) }

	// Outside, and served from the cache while nothing changes.
	for i := 0; i < 3; i++ {
		if b, err := ask(repo); b != nil || err != nil {
			t.Fatal(b, err)
		}
	}
	if asked != 1 {
		t.Fatalf("an unchanged answer was asked %d times", asked)
	}
	// Declared in the file: the next call says inside.
	declareBoundaries(t, boundary{Path: repo, Engines: []string{"codex"}, Models: []string{"acme/secure-*"}})
	if b, err := ask(repo); err != nil || b == nil || b.Path != repo {
		t.Fatalf("a boundary declared a moment ago was not seen: %v %v", b, err)
	}
	// A marker arriving in another repository, with nothing else changed: its policy is not in the
	// file, so the answer is unknown. It is an error now and on every later call, each one asked.
	if b, err := ask(other); b != nil || err != nil {
		t.Fatal(b, err)
	}
	if err := writeBoundaryMarker(filepath.Join(other, ".git"), newBoundaryID()); err != nil {
		t.Fatal(err)
	}
	before := asked
	for i := 0; i < 3; i++ {
		if b, err := ask(other); err == nil {
			t.Fatalf("a repository with a marker and no policy was answered: %v", b)
		}
	}
	if asked != before+3 {
		t.Fatalf("an unknown answer was served from the cache: asked %d times in 3 calls", asked-before)
	}
	// The file made unreadable: what was known a moment ago is unknown, at once.
	if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ask(repo); err == nil {
		t.Fatalf("an unreadable boundaries file was answered from the cache: %v", b)
	}
	// And the age is a second bound: an old answer is asked again though nothing it rests on changed.
	declareBoundaries(t)
	_ = os.Remove(filepath.Join(other, ".git", boundaryMarkerName))
	if _, err := ask(other); err != nil {
		t.Fatal(err)
	}
	before = asked
	boundaryCache.Lock()
	for key, c := range boundaryCache.answers {
		c.at = time.Now().Add(-boundaryCacheAge - time.Second)
		boundaryCache.answers[key] = c
	}
	boundaryCache.Unlock()
	if _, err := ask(other); err != nil || asked != before+1 {
		t.Fatalf("an answer past its age was served: %v, asked %d", err, asked-before)
	}
}

// A same-size rewrite inside one timestamp tick (HFS+ keeps whole seconds) must still change the
// fingerprint, so a cached process does not keep the previous rules.
func TestBoundaryFingerprintSeesSameSizeRewrite(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(boundariesPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	write := func(s string) {
		if err := os.WriteFile(boundariesPath(), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(boundariesPath(), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	at := t.TempDir()
	write(`{"a":"claude"}`)
	before := boundaryFingerprint(at)
	write(`{"a":"gemini"}`)
	if boundaryFingerprint(at) == before {
		t.Fatal("same-size rewrite with the same mtime left the fingerprint unchanged")
	}
}
