package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// declareBoundaries writes a boundaries file through the same path the commands use.
func declareBoundaries(t *testing.T, list ...boundary) {
	t.Helper()
	if err := withBoundaryLock(func() error { return saveBoundaries(list) }); err != nil {
		t.Fatal(err)
	}
}

// A pattern matches the whole id, provider included; `*` is the only special character.
func TestBoundaryModelPatterns(t *testing.T) {
	for _, c := range []struct {
		pattern, id string
		want        bool
	}{
		{"acme/secure-large", "acme/secure-large", true},
		{"acme/secure", "acme/secure-large", false}, // no partial segment
		{"acme/secure*", "acme/secure-large", true},
		{"acme/secure-*", "acme/secure-large", true},
		{"acme/secure-*", "acme/secure", false},
		{"secure-large", "acme/secure-large", false}, // the provider is part of the id
		{"*/secure-large", "acme/secure-large", true},
		{"acme/*", "acme/team/secure-large", true}, // * crosses a slash
		{"acme/*-large", "acme/secure-large", true},
		{"acme/*-large", "acme/secure-small", false},
		{"a*b*c", "a-b-c", true},
		{"a*b*c", "a-c-b", false},
		{"ab*b", "ab", false}, // the prefix and the suffix may not share characters
		{"*", "anything/at-all", true},
		{"acme/Secure-*", "acme/secure-large", false}, // case matters
		{"acme/tiny[1m]", "acme/tiny[1m]", true},      // brackets are ordinary characters
		{"acme/tiny[1m]", "acme/tiny1", false},
	} {
		b := &boundary{Models: []string{"other/never", c.pattern}}
		if got := b.allowsModel(c.id); got != c.want {
			t.Errorf("pattern %q, id %q: allowed = %v, want %v", c.pattern, c.id, got, c.want)
		}
	}
	if (&boundary{}).allowsModel("acme/secure-large") {
		t.Error("a boundary with no patterns allowed a model")
	}
	b := &boundary{Engines: []string{"opencode"}}
	if !b.allowsEngine("opencode") || b.allowsEngine("claude") || b.allowsEngine("OpenCode") {
		t.Error("allowsEngine is not exact membership of the list")
	}
}

// Each bad file is refused whole, with the line named, and the paths the last good version named
// are refused by boundaryFor until it is fixed.
func TestBoundaryFileRefusedWholeNamesTheLine(t *testing.T) {
	good := `{
  "boundaries": [
    {
      "path": "/work/one",
      "engines": ["opencode"],
      "models": ["acme/secure-*"],
      "default_model": "acme/secure-large"
    },
    {
      "path": "/work/two",
      "engines": ["opencode"],
      "models": ["acme/secure-*"]
    }
  ]
}
`
	for _, c := range []struct{ name, body, want string }{
		{"unknown field", strings.Replace(good, `"path": "/work/two",`, `"path": "/work/two",`+"\n      "+`"allow_all": true,`, 1), `line 11: unknown field "allow_all"`},
		{"unknown top field", strings.Replace(good, "  ]\n", "  ],\n  \"version\": 2\n", 1), `line 15: unknown field "version"`},
		{"bad pattern", strings.Replace(good, `"models": ["acme/secure-*"]`+"\n", `"models": ["acme/secure large"]`+"\n", 1), `line 12: "acme/secure large" is not a model pattern: a pattern is a model id (ASCII letters, digits and . _ : / @ + = - [ ]) in which * stands for any run of characters`},
		{"truncated", good[:strings.Index(good, `"path": "/work/two"`)+10], `line 10: the file is cut off (unexpected EOF)`},
		{"empty", "", `line 1: the file is cut off (EOF)`},
		{"unknown engine", strings.Replace(good, `"engines": ["opencode"],`+"\n      "+`"models": ["acme/secure-*"]`+"\n", `"engines": ["nosuch"]`+"\n", 1), `line 11: "nosuch" is not an engine partyline knows (known: claude, codex, gemini, opencode, goose, antigravity, llm, prime-agent)`},
		{"default outside patterns", strings.Replace(good, `"default_model": "acme/secure-large"`, `"default_model": "other/large"`, 1), `line 7: default_model "other/large" matches none of the boundary's model patterns (acme/secure-*)`},
		{"relative path", strings.Replace(good, `"/work/two"`, `"work/two"`, 1), `line 10: path "work/two" is not an absolute path`},
		{"twice", strings.Replace(good, `"/work/two"`, `"/work/one"`, 1), `line 10: path "/work/one" is declared twice`},
		{"wrong type", strings.Replace(good, `"engines": ["opencode"],`+"\n      "+`"models": ["acme/secure-*"]`+"\n", `"engines": "opencode"`+"\n", 1), `line 11: engines must be a JSON []string, and it is a string`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			if err := os.WriteFile(boundariesPath(), []byte(good), 0o600); err != nil {
				t.Fatal(err)
			}
			if b, err := boundaryFor("/work/two/src"); err != nil || b == nil || b.Path != "/work/two" {
				t.Fatalf("the good file: boundary %+v, err %v", b, err)
			}
			if err := os.WriteFile(boundariesPath(), []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := parseBoundaries([]byte(c.body)); err == nil || err.Error() != c.want {
				t.Fatalf("parse error:\n got %v\nwant %s", err, c.want)
			}
			want := "the boundaries file " + boundariesPath() + " cannot be read: " + c.want + ", and /work/one/x was in the boundary /work/one when it could last be read. Fix or restore the file; `ptln boundary ls` shows what is wrong with it"
			if b, err := boundaryFor("/work/one/x"); b != nil || err == nil || err.Error() != want {
				t.Fatalf("boundaryFor of a named path:\n got %v\nwant %s", err, want)
			}
			if b, err := boundaryFor("/work/elsewhere"); b != nil || err != nil {
				t.Fatalf("a path the file never named: boundary %+v, err %v", b, err)
			}
			if err := os.WriteFile(boundariesPath(), []byte(good), 0o600); err != nil {
				t.Fatal(err)
			}
			if b, err := boundaryFor("/work/one/x"); err != nil || b == nil {
				t.Fatalf("after the fix: boundary %+v, err %v", b, err)
			}
		})
	}
}

// The states of the two files, each through boundaryFor.
func TestBoundaryFileStates(t *testing.T) {
	inside, outside := "/work/one/src", "/somewhere/else"
	one := boundary{Path: "/work/one", Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}}
	check := func(t *testing.T, dir string, wantBoundary bool, wantErr string) {
		t.Helper()
		b, err := boundaryFor(dir)
		if (b != nil) != wantBoundary || (err == nil) != (wantErr == "") || err != nil && !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("boundaryFor(%s) = %+v, %v; want boundary %v, error containing %q", dir, b, err, wantBoundary, wantErr)
		}
	}
	t.Run("absent and no list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		check(t, inside, false, "")
		check(t, outside, false, "")
		if entries, _ := os.ReadDir(stateDir()); len(entries) != 0 {
			t.Fatalf("asking wrote state: %v", entries)
		}
	})
	t.Run("unreadable with a list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		_ = os.WriteFile(boundariesPath(), []byte("{not json"), 0o600)
		check(t, inside, false, "cannot be read: line 1: not valid JSON here")
		check(t, inside, false, "was in the boundary /work/one when it could last be read")
		check(t, outside, false, "")
	})
	t.Run("unreadable with no list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_ = os.WriteFile(boundariesPath(), []byte("{not json"), 0o600)
		for _, dir := range []string{inside, outside, "/"} {
			check(t, dir, false, "no list of the boundaries it declared survives, so whether "+dir+" is in a boundary is unknown")
		}
	})
	t.Run("unreadable with an unreadable list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		_ = os.WriteFile(boundariesPath(), []byte("{not json"), 0o600)
		_ = os.WriteFile(boundariesListPath(), []byte("[\"/work"), 0o600)
		check(t, inside, false, "is unknown")
		check(t, outside, false, "is unknown")
	})
	t.Run("missing with a list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		_ = os.Remove(boundariesPath())
		check(t, inside, false, "the boundaries file "+boundariesPath()+" is missing, and boundaries were declared in it before, and "+inside+" was in the boundary /work/one")
		check(t, outside, false, "")
	})
	t.Run("a hand edit that reads adds to the list and takes nothing off it", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		edited := strings.ReplaceAll(mustRead(t, boundariesPath()), "/work/one", "/work/moved")
		_ = os.WriteFile(boundariesPath(), []byte(edited), 0o600)
		check(t, "/work/moved/x", true, "")
		check(t, inside, false, "")
		_ = os.WriteFile(boundariesPath(), []byte("{"), 0o600)
		check(t, "/work/moved/x", false, "was in the boundary /work/moved")
		check(t, inside, false, "was in the boundary /work/one")
	})
	// Nothing but `ptln boundary rm` makes a boundary go away: not an emptied file, not a file
	// with the list given twice, not a list overwritten with null.
	for name, body := range map[string]string{"an empty object": "{}", "null": "null", "an array": "[]", "a list given twice": `{"boundaries":[{"path":"/work/one","engines":[],"models":[]}],"boundaries":[]}`, "a null list": `{"boundaries":null}`} {
		t.Run("the file replaced by "+name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			declareBoundaries(t, one)
			_ = os.WriteFile(boundariesPath(), []byte(body), 0o600)
			check(t, inside, false, "cannot be read: line 1: ")
			check(t, inside, false, "was in the boundary /work/one when it could last be read")
			if got := mustRead(t, boundariesListPath()); !strings.Contains(got, "/work/one") {
				t.Fatalf("the list was rewritten from a file that cannot be read: %s", got)
			}
		})
	}
	t.Run("a readable file that names nothing does not shrink the list", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		_ = os.WriteFile(boundariesPath(), []byte(`{"boundaries":[]}`), 0o600)
		check(t, inside, false, "")
		_ = os.Remove(boundariesPath())
		check(t, inside, false, "is missing, and boundaries were declared in it before, and "+inside+" was in the boundary /work/one")
	})
	t.Run("the file deleted and the list overwritten with null", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		declareBoundaries(t, one)
		_ = os.Remove(boundariesPath())
		_ = os.WriteFile(boundariesListPath(), []byte("null"), 0o600)
		check(t, inside, false, "is unknown")
		check(t, outside, false, "is unknown")
	})
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The file is written whole, private, and with no temporary file left beside it.
func TestBoundaryFileIsWrittenPrivately(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	declareBoundaries(t, boundary{Path: "/work/one", Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	for _, p := range []string{boundariesPath(), boundariesListPath()} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", p, info, err)
		}
	}
	entries, _ := os.ReadDir(stateDir())
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "boundaries.json boundaries.last-good.json boundaries.lock" {
		t.Fatalf("state directory holds %q", got)
	}
	if err := withBoundaryLock(func() error {
		return saveBoundaries([]boundary{{Path: "/work/one", Models: []string{"acme/secure large"}}})
	}); err == nil {
		t.Fatal("a boundary with a bad pattern was written")
	}
	if got := filepath.Base(boundariesPath()); !strings.Contains(mustRead(t, boundariesPath()), `"default_model": "acme/secure-large"`) {
		t.Fatalf("%s lost its contents after a refused write", got)
	}
}

func TestBoundaryModelPatternLength(t *testing.T) {
	for _, p := range []string{strings.Repeat("a", 200), strings.Repeat("a", 199) + "*", "*" + strings.Repeat("a", 199)} {
		if err := checkModelPattern(p); err != nil {
			t.Errorf("200-character pattern rejected: %v", err)
		}
	}
	for _, p := range []string{strings.Repeat("a", 201), strings.Repeat("a", 200) + "*", strings.Repeat("a", 199) + ";", "bad id", "é", ""} {
		if err := checkModelPattern(p); err == nil {
			t.Errorf("invalid pattern accepted: %q", p)
		}
	}
}
