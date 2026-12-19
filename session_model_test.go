package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

const testModel = "acme/secure-large"

func TestNewArgsModel(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		model string
		set   bool
		pos   []string
	}{
		{[]string{"opencode", "/tmp", "--model", testModel}, testModel, true, []string{"opencode", "/tmp"}},
		{[]string{"opencode", "--model=" + testModel, "/tmp"}, testModel, true, []string{"opencode", "/tmp"}},
		{[]string{"opencode", "/tmp", "--model", ""}, "", true, []string{"opencode", "/tmp"}},
		{[]string{"opencode", "/tmp", "--model"}, "", true, []string{"opencode", "/tmp"}},
		{[]string{"opencode", "--model="}, "", true, []string{"opencode"}},
		{[]string{"opencode", "/tmp", "--model", "-x"}, "-x", true, []string{"opencode", "/tmp"}},
		{[]string{"claude", "--worktree", "w", "--model", "opus"}, "opus", true, []string{"claude"}},
		{[]string{"claude", "/tmp"}, "", false, []string{"claude", "/tmp"}},
	} {
		n := parseNewArgs(tc.args)
		if n.model != tc.model || n.setModel != tc.set || !reflect.DeepEqual(n.pos, tc.pos) {
			t.Errorf("parseNewArgs(%q) = model %q set %v pos %q", tc.args, n.model, n.setModel, n.pos)
		}
	}
}

// Refused by check, which `ptln new` runs before tmux is touched or a worktree is made.
func TestNewRefusesABadModelBeforeLaunch(t *testing.T) {
	const rule = "a model id is ASCII letters, digits and . _ : / @ + = - [ ] only, starting with a letter or digit"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"opencode", "/tmp", "--model", ""}, `--model needs a model id, and it was empty`},
		{[]string{"opencode", "/tmp", "--model"}, `--model needs a model id, and it was empty`},
		{[]string{"opencode", "/tmp", "--model", "-x"}, `--model "-x" is not a model id: character 1 is '-' (U+002D); ` + rule},
		{[]string{"claude", "--model", "opus 4"}, `--model "opus 4" is not a model id: character 5 is ' ' (U+0020); ` + rule},
		{[]string{"claude", "--model=a\x07b"}, `--model "a\ab" is not a model id: character 2 is '\a' (U+0007); ` + rule},
		{[]string{"opencode", "--model", "acme/secure-large;"}, `--model "acme/secure-large;" is not a model id: character 18 is ';' (U+003B); ` + rule},
		{[]string{"opencode", "--model", "acme\u200b/secure-large"}, `--model "acme\u200b/secure-large" is not a model id: character 5 is '\u200b' (U+200B); ` + rule},
		{[]string{"goose", "--model", testModel}, `--model is not available for goose: partyline has no confirmed model flag for its interactive session, so choose the model inside goose`},
		{[]string{"agy", "--model", ""}, `--model needs a model id, and it was empty`},
	} {
		if err := parseNewArgs(tc.args).check(); err == nil || err.Error() != tc.want {
			t.Errorf("check(%q) = %v, want %q", tc.args, err, tc.want)
		}
	}
	for _, ok := range [][]string{{"opencode", "--model", testModel}, {"agy", "--model", "m1"}, {"goose"}} {
		if err := parseNewArgs(ok).check(); err != nil {
			t.Errorf("check(%q) refused: %v", ok, err)
		}
	}
}

// A model flag already on the argv (typed into the menu's custom flags) gives way to the model
// that was picked: one model flag, the picked one. With no model picked the typed one is THE
// model: it is recorded, so the argv and the record cannot disagree.
func TestTypedModelFlagAndPickedModel(t *testing.T) {
	spec, err := startOnModel(Spec{Argv: []string{"codex", "--full-auto", "-m", "other", "--model=another"}}, testModel)
	if want := []string{"codex", "-m", testModel, "--full-auto"}; err != nil || !reflect.DeepEqual(spec.Argv, want) || spec.LaunchModel != testModel {
		t.Fatalf("startOnModel = %v model %q err %v; want %v", spec.Argv, spec.LaunchModel, err, want)
	}
	typed, err := startOnModel(Spec{Argv: []string{"codex", "--full-auto", "--model=gpt-5"}}, "")
	if want := []string{"codex", "-m", "gpt-5", "--full-auto"}; err != nil || !reflect.DeepEqual(typed.Argv, want) || typed.LaunchModel != "gpt-5" {
		t.Fatalf("typed model, default picked = %v model %q err %v; want %v recorded", typed.Argv, typed.LaunchModel, err, want)
	}
	plain, err := startOnModel(Spec{Argv: []string{"codex", "--full-auto"}}, "")
	if err != nil || !reflect.DeepEqual(plain.Argv, []string{"codex", "--full-auto"}) || plain.LaunchModel != "" {
		t.Fatalf("no model anywhere = %+v, %v", plain, err)
	}
	// Forms partyline cannot read as a model: with "default model" they are left exactly as typed
	// and nothing is recorded; with a model picked the launch is refused, not half-managed.
	for _, argv := range [][]string{
		{"codex", "-c", `model="other"`},
		{"codex", "--profile", "work"},
		{"codex", "-c", "model_provider=acme"},
		{"claude", "--settings", `{"model":"other"}`},
		{"codex", "-m", "a", "-m", "b"},
	} {
		left, err := startOnModel(Spec{Argv: argv}, "")
		if err != nil || !reflect.DeepEqual(left.Argv, argv) || left.LaunchModel != "" {
			t.Errorf("default model with %v = %+v, %v; want it untouched and unrecorded", argv, left, err)
		}
		_, err = startOnModel(Spec{Argv: argv}, testModel)
		if argv[1] == "-m" { // two typed model flags are both managed spellings: the picked model replaces them
			if err != nil {
				t.Errorf("picked model with %v: %v", argv, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "already sets a model in a way partyline cannot manage") {
			t.Errorf("picked model with %v: err = %v, want a refusal", argv, err)
		}
	}
}

// A spec recorded on a model it cannot be put on is refused by name, never started without it.
func TestWithLaunchModelFailsClosed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		sp   Spec
		want string
	}{
		{Spec{Label: "api", Argv: []string{"goose", "session"}, LaunchModel: testModel},
			`not starting "api": --model is not available for goose: partyline has no confirmed model flag for its interactive session, so choose the model inside goose`},
		{Spec{Key: "ses_7", Argv: []string{"opencode", "--session", "ses_7"}, LaunchModel: "x;kill-server"},
			`not starting session ses_7: --model "x;kill-server" is not a model id: character 2 is ';' (U+003B); a model id is ASCII letters, digits and . _ : / @ + = - [ ] only, starting with a letter or digit`},
		{Spec{Label: "c", Argv: []string{"codex", "resume", "t1", "-c", "model=other"}, LaunchModel: "gpt-5"},
			`not starting "c": --model gpt-5 cannot be set for codex: its command already sets a model in a way partyline cannot manage (config override model)`},
	} {
		got, err := withLaunchModel(tc.sp)
		if err == nil || err.Error() != tc.want {
			t.Errorf("withLaunchModel(%v) err = %v, want %q", tc.sp.Argv, err, tc.want)
		}
		if !reflect.DeepEqual(got.Argv, tc.sp.Argv) {
			t.Errorf("a refused spec's argv changed: %v", got.Argv)
		}
		// prepareLaunchSpec does not launch; it hands the spec on for the launch point to refuse
		if p := prepareLaunchSpec(tc.sp); p.LaunchModel != tc.sp.LaunchModel {
			t.Errorf("prepareLaunchSpec dropped the recorded model: %+v", p)
		}
	}
	if got, err := withLaunchModel(Spec{Argv: []string{"goose", "session"}}); err != nil || got.LaunchModel != "" {
		t.Errorf("a spec with no model was refused: %v", err)
	}
}

func TestWorkspaceKeepsTheLaunchModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	fresh, err := startOnModel(Spec{Label: "opencode", Key: "new-opencode-1", Argv: []string{"opencode"}, Dir: dir}, testModel)
	if err != nil {
		t.Fatal(err)
	}
	saveWorkspace([]Spec{fresh, {Label: "plain", Key: "ses_plain", Argv: []string{"opencode", "--session", "ses_plain"}, Dir: dir}})
	got := loadWorkspace()
	if len(got) != 2 || got[0].LaunchModel != testModel || !reflect.DeepEqual(got[0].Argv, []string{"opencode", "-m", testModel}) {
		t.Fatalf("restored %+v", got)
	}
	if got[1].LaunchModel != "" || !reflect.DeepEqual(got[1].Argv, []string{"opencode", "--session", "ses_plain"}) {
		t.Fatalf("a session with no model came back changed: %+v", got[1])
	}
	// The file an older build reads: the flag is in Argv, so a build that ignores the new field
	// still starts the session on the model.
	raw, _ := os.ReadFile(workspacePath())
	var onDisk []map[string]any
	if json.Unmarshal(raw, &onDisk) != nil || onDisk[0]["LaunchModel"] != testModel || strings.Contains(string(raw), `"LaunchModel": ""`) {
		t.Fatalf("workspace file: %s", raw)
	}
}

// A workspace file written before the field existed loads as it always did.
func TestWorkspaceFromAnOlderBuildStillLoads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	old := `[{"Label":"opencode · api","Key":"ses_old","Model":"","Argv":["opencode","--session","ses_old"],"Dir":"/tmp","Thread":"","ThreadLabel":"","Engine":"","MCPs":null}]`
	if err := os.WriteFile(workspacePath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadWorkspace()
	if len(got) != 1 || got[0].Key != "ses_old" || got[0].LaunchModel != "" || !reflect.DeepEqual(got[0].Argv, []string{"opencode", "--session", "ses_old"}) {
		t.Fatalf("loaded %+v", got)
	}
}

// A saved spec whose argv lost the flag (or carries a different one) is put back on the recorded
// model by the preparation every launch path runs.
func TestPrepareLaunchSpecRestoresTheModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct{ argv, want []string }{
		{[]string{"opencode", "--session", "s1"}, []string{"opencode", "-m", testModel, "--session", "s1"}},
		{[]string{"opencode", "-m", "other", "--session", "s1"}, []string{"opencode", "-m", testModel, "--session", "s1"}},
		{[]string{"gemini", "--resume", "s1"}, []string{"gemini", "-m", testModel, "--resume", "s1"}},
		{[]string{"agy", "--conversation", "s1"}, []string{"agy", "--model", testModel, "--conversation", "s1"}},
	} {
		got := prepareLaunchSpec(Spec{Argv: tc.argv, LaunchModel: testModel})
		if !reflect.DeepEqual(got.Argv, tc.want) {
			t.Errorf("prepareLaunchSpec(%v) = %v, want %v", tc.argv, got.Argv, tc.want)
		}
		if again := prepareLaunchSpec(got); !reflect.DeepEqual(again.Argv, got.Argv) {
			t.Errorf("not idempotent: %v then %v", got.Argv, again.Argv)
		}
	}
	// A spec saved with a model flag and no record (an older build, or a flag typed by hand) is
	// recorded on that model; one partyline cannot read is left exactly as it was.
	if got := prepareLaunchSpec(Spec{Argv: []string{"opencode", "--session", "s1", "-m", testModel}}); got.LaunchModel != testModel || !reflect.DeepEqual(got.Argv, []string{"opencode", "-m", testModel, "--session", "s1"}) {
		t.Errorf("adopted = %+v", got)
	}
	if got := prepareLaunchSpec(Spec{Argv: []string{"opencode", "--session", "s1", "-mfoo"}}); got.LaunchModel != "" || !reflect.DeepEqual(got.Argv, []string{"opencode", "--session", "s1", "-mfoo"}) {
		t.Errorf("an unreadable model flag was touched: %+v", got)
	}
	// claude and codex gain their own wiring too; the model flag sits where each accepts it.
	claude := prepareLaunchSpec(Spec{Argv: []string{"claude", "--resume", "s1"}, LaunchModel: testModel}).Argv
	if !reflect.DeepEqual(claude[:5], []string{"claude", "--model", testModel, "--resume", "s1"}) {
		t.Errorf("claude resume = %v", claude)
	}
	codex := prepareLaunchSpec(Spec{Argv: []string{"codex", "resume", "s1"}, LaunchModel: testModel}).Argv
	if !reflect.DeepEqual(codex[:5], []string{"codex", "resume", "s1", "-m", testModel}) {
		t.Errorf("codex resume = %v", codex)
	}
}

// A fork the engine made, and a new codex once its thread is known, keep the parent's model.
func TestForkAndCodexClaimKeepTheModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	parent, _ := startOnModel(Spec{Key: "p1", Argv: []string{"claude", "--resume", "p1"}}, "opus")
	fork := parent
	fork.Argv = forkArgv(parent.Argv, "f1")
	if got := prepareLaunchSpec(fork); got.LaunchModel != "opus" || !reflect.DeepEqual(got.Argv[:5], []string{"claude", "--model", "opus", "--resume", "f1"}) {
		t.Errorf("fork = %+v", got)
	}
	fresh, _ := startOnModel(Spec{Key: "new-codex-1", Argv: []string{"codex", "--full-auto"}}, testModel)
	claimed := claimedCodexSpec(fresh, "thread-z")
	if want := []string{"codex", "resume", "thread-z", "-m", testModel, "--full-auto"}; claimed.LaunchModel != testModel || !reflect.DeepEqual(claimed.Argv, want) {
		t.Errorf("claimed codex = %+v, want argv %v", claimed, want)
	}
	if again, err := withLaunchModel(claimed); err != nil || !reflect.DeepEqual(again.Argv, claimed.Argv) {
		t.Errorf("claimed argv is not stable: %v", again.Argv)
	}
}
