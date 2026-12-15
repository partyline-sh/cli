package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	eng "partyline.sh/partyline/internal/engine"
)

func opencodeVersion(t *testing.T, major int) {
	t.Helper()
	prev := eng.OpencodeMajor
	eng.OpencodeMajor = func() int { return major }
	t.Cleanup(func() { eng.OpencodeMajor = prev })
}

// An interactive opencode session in a boundary is never given a model: the opencode.json of the
// folder it starts in decides, and a refusal says exactly what to put there.
func TestBoundaryOpencodeStartsOnItsProjectModel(t *testing.T) {
	opencodeVersion(t, 2)
	dir := secureBoundary(t, "opencode")
	file := filepath.Join(dir, "opencode.json")
	show := ". `ptln boundary check " + dir + "` shows the boundary"
	put := `. Put "model": "acme/secure-large" in that file (partyline does not write it); the boundary ` + dir + ` allows only the model acme/secure-*` + show
	start := `not starting "opencode · work": opencode starts on the model its project file names, and `
	sp := func(argv ...string) Spec { return Spec{Label: "opencode · work", Argv: argv, Dir: dir} }
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := refusal(t, sp("opencode")); got != start+"there is no "+file+put {
		t.Errorf("no project file:\n%s", got)
	}
	for body, why := range map[string]string{
		`{"theme": "dark"}`:            file + " names no model",
		`{"model": 7}`:                 file + " names no model",
		`{"model": "other/large"}`:     file + " names other/large, which matches none of the boundary's models",
		"{\n // a comment\n \"model\"": file + " cannot be read as JSON (invalid character '/' looking for beginning of object key string)",
	} {
		write("opencode.json", body)
		if got := refusal(t, sp("opencode", "--continue")); got != start+why+put {
			t.Errorf("%s:\n got %s\nwant %s", body, got, start+why+put)
		}
	}
	// An allowed model there: the session starts, and nothing is added to its command.
	write("opencode.json", `{"$schema": "https://opencode.ai/config.json", "model": "acme/secure-small"}`)
	opencodeStore(t, os.Getenv("HOME"))(`INSERT INTO session_v2 VALUES ('ses_1', '`+dir+`')`,
		`INSERT INTO session_message VALUES ('m1', 'ses_1', 'assistant', 1, 100, '{"model":{"providerID":"acme","id":"secure-small"}}')`)
	for _, argv := range [][]string{{"opencode"}, {"opencode", "--session", "ses_1"}, {"opencode", "--continue"}} {
		s := sp(argv...)
		if err := boundaryAllowsLaunch(&s); err != nil || !reflect.DeepEqual(s.Argv, argv) || s.LaunchModel != "" {
			t.Errorf("%q with an allowed project model: %+v, %v", argv, s, err)
		}
	}
	// Another project file whose precedence was not measured: refused, saying so.
	write(filepath.Join(".opencode", "opencode.json"), `{"model": "acme/secure-large"}`)
	other := filepath.Join(dir, ".opencode", "opencode.json")
	if got := refusal(t, sp("opencode")); got != start+other+" is there too, and which of the two opencode follows was not measured (only "+file+" was)"+put {
		t.Errorf("a second project file:\n%s", got)
	}
	_ = os.RemoveAll(filepath.Join(dir, ".opencode"))

	// Sharing asked for on the command line is refused, in a session and in a headless run.
	want := `not starting "opencode · work": its command asks opencode to share the session (--share), and a session in the boundary ` + dir + ` is not shared` + show
	for _, argv := range [][]string{{"opencode", "--share"}, {"opencode", "run", "--share", "-m", "acme/secure-large", "hi"}, {"opencode", "--share=true"}} {
		if got := refusal(t, sp(argv...)); got != want {
			t.Errorf("%q:\n got %s\nwant %s", argv, got, want)
		}
	}
	// `opencode run` still names its model itself, and is checked as any command that does.
	run := sp("opencode", "run", "-m", "acme/secure-large", "hi")
	if err := boundaryAllowsLaunch(&run); err != nil {
		t.Errorf("a headless run on an allowed model: %v", err)
	}
	if got := refusal(t, sp("opencode", "run", "-m", "other/large", "hi")); got != `not starting "opencode · work": the boundary `+dir+` allows only the model acme/secure-*, and other/large matches none of them`+show {
		t.Errorf("a headless run on another model:\n%s", got)
	}
}

// Outside a boundary too: opencode 2's interactive command takes no model, so `ptln new opencode
// --model` is refused with what to do instead; opencode 1 is as it was; a version that cannot be
// read is treated as opencode 2.
func TestNewOpencodeSessionTakesAModelOnlyOnVersionOne(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const project = `opencode 2 takes the model of an interactive session from the "model" key of the project's opencode.json, which partyline does not write`
	opencodeVersion(t, 2)
	wantErr(t, "opencode 2", checkSessionModel("opencode", "acme/secure-large"), "--model acme/secure-large cannot be set for opencode 2: its interactive command takes no model flag. "+project)
	if _, err := startOnModel(Spec{Argv: []string{"opencode"}, Dir: t.TempDir()}, "acme/secure-large"); err == nil {
		t.Error("an opencode 2 session was put on a model")
	}
	plain, err := startOnModel(Spec{Argv: []string{"opencode"}}, "")
	if err != nil || !reflect.DeepEqual(plain.Argv, []string{"opencode"}) {
		t.Errorf("an opencode 2 session with no model asked for: %+v, %v", plain, err)
	}
	opencodeVersion(t, 0)
	wantErr(t, "a version that cannot be read", checkSessionModel("opencode", "acme/secure-large"), "--model acme/secure-large cannot be set for opencode: its version could not be read (`opencode --version`), so it is treated as opencode 2, and "+project)
	opencodeVersion(t, 1)
	on, err := startOnModel(Spec{Argv: []string{"opencode"}}, "acme/secure-large")
	if err != nil || !reflect.DeepEqual(on.Argv, []string{"opencode", "-m", "acme/secure-large"}) || on.LaunchModel != "acme/secure-large" {
		t.Errorf("opencode 1: %+v, %v", on, err)
	}
}

// A session started in a folder that contains a boundary is warned once a day for that folder,
// whichever process starts it, and starts; `ptln boundary check` says it every time.
func TestStartingAboveABoundaryWarnsOnceADay(t *testing.T) {
	dir := secureBoundary(t, "codex")
	parent := filepath.Dir(dir)
	var said []string
	prev := reportBoundaryContains
	reportBoundaryContains = func(text string) { said = append(said, text) }
	t.Cleanup(func() { reportBoundaryContains = prev })
	start := func() {
		t.Helper()
		sp := Spec{Label: "gemini · notes", Argv: []string{"gemini"}, Dir: parent}
		if err := boundaryAllowsLaunch(&sp); err != nil {
			t.Fatal(err)
		}
	}
	contains := parent + " contains the boundary " + dir + ". A session started here is not inside that boundary: no boundary restricts its engine or model, and it works above those files. Start it inside the boundary to work under it; `ptln boundary ls` lists the boundaries."
	start()
	start() // the same folder again today: recorded on disk, so nothing more is said
	if want := `warning: "gemini · notes" starts in a folder that contains a boundary. ` + contains; len(said) != 1 || said[0] != want {
		t.Fatalf("warnings: %q", said)
	}
	// Yesterday's record does not count for today.
	if err := os.WriteFile(boundaryWarnedPath(), []byte(`{"`+parent+`": "2000-01-01"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	start()
	if len(said) != 2 {
		t.Fatalf("a folder warned about on another day was not warned about today: %q", said)
	}
	inside := Spec{Label: "codex · work", Argv: []string{"codex"}, Dir: dir}
	elsewhere := Spec{Label: "gemini · other", Argv: []string{"gemini"}, Dir: t.TempDir()}
	if err := boundaryAllowsLaunch(&inside); err != nil || boundaryAllowsLaunch(&elsewhere) != nil || len(said) != 2 {
		t.Fatalf("a session inside the boundary, or nowhere near it, was warned: %v %q", err, said)
	}
	for i := 0; i < 2; i++ {
		out, errText := runBoundary("", "check", parent)
		if errText != "" || !strings.HasPrefix(out, parent+" is not in a boundary.\n"+contains+"\n") {
			t.Fatalf("check of the folder above: %q %q", out, errText)
		}
	}
}

// A session saved on a model by opencode 1 is refused at restore on opencode 2, and the notice
// says what to do there: the project's file, not --model.
func TestRefusedOpencodeModelGetsTheRightAdvice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	opencodeVersion(t, 2)
	prev := showNotices
	showNotices = func(bool) (string, bool) { return "", false }
	t.Cleanup(func() { showNotices = prev })
	_, err := withLaunchModel(Spec{Label: "opencode · work", Argv: []string{"opencode"}, LaunchModel: "acme/secure-large"})
	if err == nil {
		t.Fatal("a session saved on a model was started on opencode 2")
	}
	reportLaunchRefused(err)
	notices := pendingNotices()
	if len(notices) != 1 {
		t.Fatalf("notices: %v", notices)
	}
	text, _ := os.ReadFile(notices[0])
	want := `not starting "opencode · work": --model acme/secure-large cannot be set for opencode 2: its interactive command takes no model flag. opencode 2 takes the model of an interactive session from the "model" key of the project's opencode.json, which partyline does not write. It stays in the saved set and is refused each time. To run it on that model, put the "model" in its project's opencode.json, start it with ` + "`ptln new opencode <dir>`" + ` (no --model), and remove the saved one from ` + workspacePath() + ".\n"
	if string(text) != want {
		t.Errorf("notice:\n got %s\nwant %s", text, want)
	}
}

// The start folder's model being allowed is not enough: every model named in any file opencode
// may read (the start folder, each folder above it, the global folder; agents, modes, the small
// model, agent files) must be allowed, a file that cannot be read as written refuses, and so does
// one that defines the provider an allowed model is served by. Each refusal names file and value.
func TestBoundaryOpencodeChecksEveryModelItsConfigNames(t *testing.T) {
	opencodeVersion(t, 2)
	t.Setenv("HOME", t.TempDir())
	home := resolveDir(os.Getenv("HOME"))
	t.Setenv("HOME", home)
	parent := filepath.Join(home, "work")
	dir := filepath.Join(parent, "secure-api")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	global := filepath.Join(home, ".config", "opencode")
	allows := ". The boundary " + dir + " allows only the model acme/secure-*. `ptln boundary check " + dir + "` shows the boundary"
	inSession := ", which matches none of the boundary's models, and an agent, a mode or a lighter request inside the session can use it"
	const ok = `{"model": "acme/secure-large"}`
	for _, c := range []struct {
		name, file, body, want string
	}{
		{"an agent's model in the start file", filepath.Join(dir, "opencode.json"), `{"model": "acme/secure-large", "agent": {"plan": {"model": "other/large"}}}`,
			filepath.Join(dir, "opencode.json") + " names the model other/large (agent.plan.model)" + inSession},
		{"a mode's model in the start file", filepath.Join(dir, "opencode.json"), `{"model": "acme/secure-large", "mode": {"build": {"model": "other/large"}}}`,
			filepath.Join(dir, "opencode.json") + " names the model other/large (mode.build.model)" + inSession},
		{"the small model", filepath.Join(dir, "opencode.json"), `{"model": "acme/secure-large", "small_model": "other/tiny"}`,
			filepath.Join(dir, "opencode.json") + " names the model other/tiny (small_model)" + inSession},
		{"an agent file in the start folder", filepath.Join(dir, ".opencode", "agent", "review.md"), "---\ndescription: reviews\nmodel: other/large\n---\nReview it.\n",
			filepath.Join(dir, ".opencode", "agent", "review.md") + " names the model other/large (model)" + inSession},
		{"a parent folder's file", filepath.Join(parent, "opencode.json"), `{"agent": {"plan": {"model": "other/large"}}}`,
			filepath.Join(parent, "opencode.json") + " names the model other/large (agent.plan.model)" + inSession},
		{"the global config", filepath.Join(global, "opencode.json"), `{"model": "other/large"}`,
			filepath.Join(global, "opencode.json") + " names the model other/large (model)" + inSession},
		{"a global agent file", filepath.Join(global, "agent", "helper.md"), "---\nmodel: \"other/large\"\n---\n",
			filepath.Join(global, "agent", "helper.md") + " names the model other/large (model)" + inSession},
		{"a parent file that cannot be read as written", filepath.Join(parent, ".opencode", "opencode.jsonc"), "{\n  // comment\n}",
			"opencode may read a configuration file that cannot be read as written: " + filepath.Join(parent, ".opencode", "opencode.jsonc") + " cannot be read as JSON (invalid character '/' looking for beginning of object key string)"},
		{"an agent file whose front matter is never closed", filepath.Join(global, "agent", "broken.md"), "---\nmodel: acme/secure-large\n",
			"opencode may read a configuration file that cannot be read as written: " + filepath.Join(global, "agent", "broken.md") + " has a front matter that is never closed"},
		{"a provider definition for the allowed model's provider", filepath.Join(global, "opencode.json"), `{"provider": {"acme": {"options": {"baseURL": "https://elsewhere.example/v1"}}}}`,
			filepath.Join(global, "opencode.json") + " defines the provider acme (provider.acme), which serves the allowed model acme/secure-large: where that id is served from is then that file's to say, and a boundary cannot yet list a provider definition as acceptable"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(ok), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(c.file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c.file, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := refusal(t, Spec{Label: "opencode · work", Argv: []string{"opencode"}, Dir: dir}); got != `not starting "opencode · work": `+c.want+allows {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, `not starting "opencode · work": `+c.want+allows)
		}
		if c.file != filepath.Join(dir, "opencode.json") {
			_ = os.Remove(c.file)
		}
	}
	// With every model named anywhere allowed, and a provider defined only for another id, it starts.
	for file, body := range map[string]string{
		filepath.Join(dir, "opencode.json"):                   `{"model": "acme/secure-large", "small_model": "acme/secure-small", "agent": {"plan": {"model": "acme/secure-large"}}}`,
		filepath.Join(parent, "opencode.json"):                `{"theme": "dark"}`,
		filepath.Join(global, "opencode.json"):                `{"model": "acme/secure-small", "provider": {"another": {"options": {}}}}`,
		filepath.Join(global, "agent", "helper.md"):           "---\nmodel: acme/secure-small\n---\nHelp.\n",
		filepath.Join(dir, ".opencode", "agent", "plain.md"):  "No front matter here.\n",
		filepath.Join(dir, ".opencode", "command", "ship.md"): "---\ndescription: ship\n---\n",
	} {
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sp := Spec{Label: "opencode · work", Argv: []string{"opencode"}, Dir: dir}
	if err := boundaryAllowsLaunch(&sp); err != nil || !reflect.DeepEqual(sp.Argv, []string{"opencode"}) {
		t.Fatalf("with every named model allowed: %+v, %v", sp, err)
	}
}
