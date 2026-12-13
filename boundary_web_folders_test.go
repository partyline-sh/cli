package main

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Folder completion and the folder check stay inside the home folder: nothing above it is listed
// or accepted, whether reached by `..`, a full path or a link that points out.
func TestBoundaryWebFolderConfinement(t *testing.T) {
	x := newBWFix(t)
	outside := t.TempDir()
	for _, d := range []string{"work/secure-ledger/.git", "work/secure-legacy", "work/.hidden", "notes"} {
		if err := os.MkdirAll(filepath.Join(x.home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(outside, "secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(outside, filepath.Join(x.home, "work", "secure-out")))                       // points out of home
	must(os.Symlink(filepath.Join(x.home, "notes"), filepath.Join(x.home, "work", "secure-in"))) // points inside
	must(os.WriteFile(filepath.Join(x.home, "work", "secure-file"), nil, 0o644))

	list := func(q string) []string {
		t.Helper()
		code, v := x.get("/api/boundaries/folders?q=" + url.QueryEscape(q))
		if code != 200 {
			t.Fatalf("q=%q: %d %v", q, code, v)
		}
		var out []string
		for _, f := range v["folders"].([]any) {
			out = append(out, f.(map[string]any)["path"].(string))
		}
		return out
	}
	// A link is never followed while listing, whichever way it points: nothing behind it is looked at.
	if got := list("~/work/secure-"); !slices.Equal(got, []string{"~/work/secure-ledger/", "~/work/secure-legacy/"}) {
		t.Errorf("completion: %v", got)
	}
	if got := list("~/work/"); slices.Contains(got, "~/work/.hidden/") || len(got) != 2 {
		t.Errorf("a hidden folder listed without a dot typed, or a link listed: %v", got)
	}
	if got := list("~/work/.h"); !slices.Equal(got, []string{"~/work/.hidden/"}) {
		t.Errorf("a dot typed: %v", got)
	}
	for _, q := range []string{"~/../", "~/../../", outside + "/", "/", "/etc/", "~/work/secure-out/", "~/work/secure-out/se"} {
		if got := list(q); len(got) != 0 {
			t.Errorf("q=%q listed outside the home folder: %v", q, got)
		}
	}
	if code, _ := x.get("/api/boundaries/folders?q=" + url.QueryEscape("relative/path")); code != 400 {
		t.Errorf("a relative path: %d", code)
	}
	_, v := x.get("/api/boundaries/folders?q=" + url.QueryEscape("~/work/secure-led"))
	if f := v["folders"].([]any)[0].(map[string]any); len(f) != 1 {
		t.Errorf("a completion says more than its path (nothing inside an entry is looked at): %v", f)
	}

	realHome, _ := filepath.EvalSymlinks(x.home)
	for in, want := range map[string]string{
		"~/work/secure-ledger":   filepath.Join(realHome, "work", "secure-ledger"),
		"~/work/secure-ledger/":  filepath.Join(realHome, "work", "secure-ledger"),
		"~/work/secure-in":       filepath.Join(realHome, "notes"),
		"~/work/../notes":        filepath.Join(realHome, "notes"),
		x.home + "/work/../work": filepath.Join(realHome, "work"),
	} {
		if got, err := webFolder(in); err != nil || got != want {
			t.Errorf("webFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"~", "~/", "~/..", "~/../..", "~/work/secure-out", "~/work/secure-out/secret", outside, "/etc", "notes", "~/work/secure-file", "~/missing", "~/work/\x00x"} {
		if got, err := webFolder(in); err == nil {
			t.Errorf("webFolder(%q) = %q, accepted", in, got)
		}
	}
}

// The folders macOS guards with privacy prompts, and Partyline's own state, are left out of the
// home folder's listing; a path typed inside a guarded one is listed, Partyline's own never is,
// and it cannot be added.
func TestBoundaryWebFolderCompletionLeavesGuardedFoldersAlone(t *testing.T) {
	x := newBWFix(t)
	for _, d := range []string{"Desktop/a", "Documents/taxes", "Downloads", "Library/Mobile Documents", "Pictures", "Movies", "Music", ".Trash", ".partyline/loops", ".ssh", "work"} {
		if err := os.MkdirAll(filepath.Join(x.home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	list := func(q string) []string {
		t.Helper()
		_, v := x.get("/api/boundaries/folders?q=" + url.QueryEscape(q))
		var out []string
		for _, f := range v["folders"].([]any) {
			out = append(out, f.(map[string]any)["path"].(string))
		}
		return out
	}
	if got := list("~/"); !slices.Equal(got, []string{"~/work/"}) {
		t.Errorf("home listing: %v", got)
	}
	if got := list("~/D"); len(got) != 0 {
		t.Errorf("a prefix lists a guarded folder: %v", got)
	}
	if got := list("~/."); !slices.Equal(got, []string{"~/.ssh/"}) {
		t.Errorf("hidden listing: %v", got)
	}
	if got := list("~/Documents/"); !slices.Equal(got, []string{"~/Documents/taxes/"}) {
		t.Errorf("typed inside a guarded folder: %v", got)
	}
	if got := list("~/.partyline/"); len(got) != 0 {
		t.Errorf("Partyline's own state listed: %v", got)
	}
	for _, in := range []string{"~/.partyline", "~/.partyline/loops"} {
		if _, err := webFolder(in); err == nil || !strings.Contains(err.Error(), "Partyline's own state") {
			t.Errorf("webFolder(%q): %v", in, err)
		}
	}
}
