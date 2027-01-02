package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSessionDirs(t *testing.T) {
	start := t.TempDir()
	sub := filepath.Join(start, "sub")
	mkdir(t, sub)
	for _, c := range []struct {
		argv []string
		want []string
	}{
		{[]string{"codex"}, nil},
		{[]string{"codex", "--cd", "/a"}, []string{"/a"}},
		{[]string{"codex", "-C", "sub", "resume", "x"}, []string{sub, filepath.Join(start, "resume"), filepath.Join(start, "x")}},
		{[]string{"codex", "-C/a", "--cd=/b", "--add-dir", "/c"}, []string{"/a", "/b", "/c"}},
		{[]string{"codex", "--", "--cd", "/a"}, []string{"/a"}}, // read generously: asking costs nothing
		{[]string{"claude", "--add-dir", "/a", "/b", "--model", "x"}, []string{"/a", "/b"}},
		{[]string{"gemini", "--include-directories", "/a,/b"}, []string{"/a", "/b"}},
		{[]string{"agy", "--add-dir", "/a"}, []string{"/a"}},
		{[]string{"prime-agent", "--cwd", "/a", "--session-dir", "/s"}, []string{"/a"}},
		{[]string{"opencode", "sub"}, []string{sub}},
		{[]string{"opencode", "run", "-m", "acme/secure-large", "hello"}, nil}, // none of these is a directory
		{[]string{"opencode", start, "--continue"}, []string{start}},
		{[]string{"goose", "session", "--path", "/a"}, nil},
		{[]string{"not-an-engine", "--cd", "/a"}, nil},
	} {
		if got := SessionDirs(c.argv[0], c.argv, start); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %q, want %q", c.argv, got, c.want)
		}
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

// Short flags written together, and assignments that pick an endpoint, are doubt: they are
// reported, never rewritten.
func TestGroupedShortFlagsAndEndpointsAreDoubt(t *testing.T) {
	for _, c := range []struct {
		argv  []string
		doubt string
	}{
		{[]string{"opencode", "-cm", "other/large"}, "-cm may be a group of short flags that includes the model flag"},
		{[]string{"gemini", "-ym", "x"}, "-ym may be a group of short flags that includes the model flag"},
		{[]string{"opencode", "-c"}, ""},
		{[]string{"opencode", "-x9m"}, ""}, // not a run of letters
		{[]string{"claude", "-cm"}, ""},    // claude's model flag has no short form
		{[]string{"opencode", "--server", "https://models.example"}, "--server"},
		{[]string{"codex", "-c", "openai_base_url=x"}, "config override openai_base_url"},
		{[]string{"codex", "-c", "profiles.work.model=x"}, "config override profiles.work.model"},
		{[]string{"codex", "-c", `mcp_servers.partyline.command="ptln"`}, ""},
		{[]string{"codex", "-c", "model_reasoning_effort=high"}, ""},
		{[]string{"claude", "OPENAI_API_BASE=https://models.example"}, "OPENAI_API_BASE is set on the command line, which can choose the model or where it is served from"},
		{[]string{"claude", "CLAUDE_CODE_USE_BEDROCK=1"}, "CLAUDE_CODE_USE_BEDROCK is set on the command line, which can choose the model or where it is served from"},
		{[]string{"claude", "DEBUG=1", "a=b"}, ""},
	} {
		if got := UnmanagedModel(c.argv[0], c.argv); got != c.doubt {
			t.Errorf("%q: doubt %q, want %q", c.argv, got, c.doubt)
		}
	}
	// A model is not set over a doubt: the command is refused, not rewritten around it.
	if out, err := WithSessionModel("opencode", []string{"opencode", "-cm", "other/large"}, "acme/secure-large"); err == nil {
		t.Errorf("-cm was rewritten to %q", out)
	}
}
