package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The credential shapes the index redacts, each with the words around it kept, and the
// ordinary text it leaves alone.
func TestSearchRedaction(t *testing.T) {
	shape := "gh" + "p_" + strings.Repeat("Ab12", 6)
	for in, want := range map[string]string{
		"export API_KEY=abc123def":                     "export API_KEY=[redacted]",
		"AWS_SECRET_ACCESS_KEY='long value here' next": "AWS_SECRET_ACCESS_KEY=[redacted] next",
		`DB_PASSWORD="p w" ./run`:                      "DB_PASSWORD=[redacted] ./run",
		"token=abc pwd=x MYSQL_PWD=y PASSWD=z":         "token=[redacted] pwd=[redacted] MYSQL_PWD=[redacted] PASSWD=[redacted]",
		"apiKey=abc accessToken=def":                   "apiKey=[redacted] accessToken=[redacted]",
		"deploy --api-key abc --token=def -password g": "deploy --api-key [redacted] --token=[redacted] -password [redacted]",
		"curl -u admin:hunter2 https://example.com":    "curl -u admin:[redacted] https://example.com",
		"curl --user=admin:hunter2 x":                  "curl --user=admin:[redacted] x",
		"git clone https://bob:s3cr3t@example.com/r":   "git clone https://bob:[redacted]@example.com/r",
		"psql postgres://app:pw@db.internal:5432/main": "psql postgres://app:[redacted]@db.internal:5432/main",
		"mysql -u root -phunter2 shop":                 "mysql -u root -p[redacted] shop",
		"sshpass -p hunter2 ssh host":                  "sshpass -p [redacted] ssh host",
		"docker login -u bob -p hunter2 registry":      "docker login -u bob -p [redacted] registry",
		"redis-cli -a hunter2 ping":                    "redis-cli -a [redacted] ping",
		"curl -H 'Authorization: Bearer abc.def-123'":  "curl -H 'Authorization: Bearer [redacted]'",
		"Authorization: Basic dXNlcjpwYXNz":            "Authorization: Basic [redacted]",
		"send it as bearer abcdef123456 please":        "send it as bearer [redacted] please",
		"use " + shape + " here":                       "use [redacted] here",
		"the password: hunter2 is old":                 "the password: [redacted] is old",
		"my token is abc123 for staging":               "my token is [redacted] for staging",
		"secret = hunter2":                             "secret = [redacted]",
		"password:\nhunter2\nnext line":                "password:\n[redacted]\nnext line",
		// Left alone.
		"monkey=banana turkey=dinner":               "monkey=banana turkey=dinner",
		"mysql -u root -p shop":                     "mysql -u root -p shop",
		"mysql --port 3306 -P 3306":                 "mysql --port 3306 -P 3306",
		"psql -p 5432 -h db":                        "psql -p 5432 -h db",
		"https://example.com/a:b@c":                 "https://example.com/a:b@c",
		"we keep secrets in the vault":              "we keep secrets in the vault",
		"the tokenizer splits on spaces":            "the tokenizer splits on spaces",
		"sort by key and ship":                      "sort by key and ship",
		"ls -u":                                     "ls -u",
		"what the primary key=id means":             "what the primary key=[redacted] means", // NAME=value by its name: said in the docs
		"mkdir -p build/out && docker build -t x .": "mkdir -p build/out && docker build -t x .",
	} {
		if got := searchRedact(in); got != want {
			t.Errorf("%q\n became %q\n   want %q", in, got, want)
		}
	}
}

// A tool call's target is one named field of that tool, redacted and then cut. A tool with no
// named field, or a field that is not the named one, gives nothing: never "the first argument".
func TestSearchToolTargets(t *testing.T) {
	long := strings.Repeat("a", searchTargetCap-12) + " TOKEN=ZZsecretvalueZZ tail"
	for _, c := range []struct {
		tool  string
		input map[string]any
		want  string
	}{
		{"Bash", map[string]any{"command": "git status\nsecond line", "description": "DESC"}, "git status"},
		{"Bash", map[string]any{"description": "DESC only"}, ""},
		{"shell", map[string]any{"command": []string{"bash", "-lc", "ls"}}, "bash -lc ls"},
		{"exec_command", map[string]any{"cmd": "make test"}, "make test"},
		{"Bash", map[string]any{"command": long}, strings.Repeat("a", searchTargetCap-12) + " TOKEN=[reda"},
		{"Read", map[string]any{"file_path": "/work/a.go"}, "/work/a.go"},
		{"Write", map[string]any{"content": "FILECONTENT", "file_path": "/work/b.go"}, "/work/b.go"},
		{"Write", map[string]any{"content": "FILECONTENT"}, ""},
		{"Edit", map[string]any{"old_string": "FILECONTENT", "new_string": "FILECONTENT", "file_path": "/work/c.go"}, "/work/c.go"},
		{"NotebookEdit", map[string]any{"new_source": "FILECONTENT", "notebook_path": "/work/n.ipynb", "cell_id": "c1"}, "/work/n.ipynb"},
		{"NotebookEdit", map[string]any{"new_source": "FILECONTENT", "cell_id": "c1"}, ""},
		{"Grep", map[string]any{"pattern": "func main", "path": "/work"}, "func main"},
		{"Glob", map[string]any{"pattern": "**/*.go"}, "**/*.go"},
		{"WebFetch", map[string]any{"url": "https://bob:pw@example.com/private/path?token=abc", "prompt": "PROMPT"}, "example.com"},
		{"WebFetch", map[string]any{"prompt": "PROMPT"}, ""},
		{"WebSearch", map[string]any{"query": "QUERY"}, ""},
		{"Task", map[string]any{"prompt": "PROMPT", "description": "DESC"}, ""},
		{"apply_patch", map[string]any{"input": "*** Begin Patch\nFILECONTENT"}, ""},
		{"mcp__notes__save", map[string]any{"body": "FILECONTENT"}, ""},
	} {
		raw, _ := json.Marshal(c.input)
		got := searchToolTarget(c.tool, raw)
		if got != c.want || strings.Contains(got, "ZZsecret") {
			t.Errorf("%s %s: %q, want %q", c.tool, raw, got, c.want)
		}
	}
}

// --project compares paths by characters, whatever they are written in; titles and excerpts are
// shown without the characters that reorder or hide text; and a folder or lock left open to
// others is closed when the index is opened.
func TestSearchPathsCharactersAndModes(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1", searchClaudeSaid("user", "/work/проект/api", "2026-03-01T10:00:00Z", "the heron in a folder not written in ASCII"))
	f.claude("c2", searchClaudeSaid("user", "/work/проектор", "2026-03-01T10:00:00Z", "the heron next door"))
	f.claude("c3", searchClaudeSaid("user", "/work/plain", "2026-03-01T10:00:00Z", "safe‮heron‬ txt​.exe and ⁦more⁩ of the kestrel"))
	f.run()
	if got := searchSessionsOf(f.query(searchQuery{Words: "heron", Project: "/work/проект"})); got != "claude:c1" {
		t.Errorf("--project with a path not in ASCII: %q", got)
	}
	hits := f.find("kestrel")
	if len(hits) != 1 {
		t.Fatalf("hits: %d", len(hits))
	}
	for _, shown := range []string{hits[0].Title, hits[0].Excerpt} {
		if strings.ContainsAny(shown, "‮‬​⁦⁩") || !strings.Contains(shown, "safeheron txt.exe and more of the") {
			t.Errorf("shown with invisible characters, or without the text around them: %q", shown)
		}
	}
	for _, hl := range hits[0].Highlights {
		if hits[0].Excerpt[hl[0]:hl[1]] != "kestrel" {
			t.Errorf("highlight after stripping: %q", hits[0].Excerpt[hl[0]:hl[1]])
		}
	}

	lock := filepath.Join(searchDir(), "lock")
	for path, mode := range map[string]os.FileMode{searchDir(): 0o755, lock: 0o644, searchIndexPath(): 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	f.run()
	for path, want := range map[string]os.FileMode{searchDir(): 0o700, lock: 0o600, searchIndexPath(): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s is %v, want %v", filepath.Base(path), info.Mode().Perm(), want)
		}
	}
}
