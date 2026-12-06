package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// Reopening from the picker: the Spec is rebuilt from the engine's store, and the model comes

// back from the record made under the session's own id.

func TestReopenedSessionStartsOnTheRecordedModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	recordLaunchModel(Spec{Key: "ses_1", Argv: []string{"opencode", "-m", testModel, "--session", "ses_1"}, Dir: "/tmp", LaunchModel: testModel})
	s := aiSession{Tool: "opencode", ID: "ses_1", Cwd: "/tmp", resumeDir: "/tmp", resumeArgv: []string{"opencode", "--session", "ses_1"}}
	sp := launcherSpec(s, nil)
	if sp.LaunchModel != testModel || !reflect.DeepEqual(sp.Argv, []string{"opencode", "-m", testModel, "--session", "ses_1"}) {
		t.Fatalf("launcherSpec = %+v", sp)
	}
	if !reflect.DeepEqual(s.resumeArgv, []string{"opencode", "--session", "ses_1"}) {
		t.Errorf("the session's own resume argv was modified: %v", s.resumeArgv)
	}
	// the same id under another engine is another session
	if got := recordedLaunchModel(aiSession{Tool: "gemini", ID: "ses_1"}); got != "" {
		t.Errorf("another engine's session took the record: %q", got)
	}
}

// The reviewer's first scenario. A session is started on a model under a placeholder key; a

// different session of that engine is then started by hand in the same folder. Neither is given

// a model on reopen: the only link between a placeholder and a session id would be a guess.

func TestHandStartedSessionInTheSameFolderGetsNoModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	recordLaunchModel(Spec{Key: "new-gemini-1", Argv: []string{"gemini", "-m", testModel}, Dir: dir, LaunchModel: testModel})
	recordLaunchModel(Spec{Key: "wt-spike-2", Argv: []string{"gemini", "-m", testModel}, Dir: dir, LaunchModel: testModel})
	recordLaunchModel(Spec{Key: "new-claude-3·kg", Argv: []string{"claude", "--model", "opus"}, Dir: dir, LaunchModel: "opus"})
	if _, err := os.Stat(launchModelsPath()); !os.IsNotExist(err) {
		b, _ := os.ReadFile(launchModelsPath())
		t.Fatalf("a placeholder launch was written to the store: %s", b)
	}
	for _, id := range []string{"hand-started", "the-real-one"} {
		s := aiSession{Tool: "gemini", ID: id, Cwd: dir, resumeDir: dir, resumeArgv: []string{"gemini", "--resume", id}}
		sp := launcherSpec(s, nil)
		if sp.LaunchModel != "" || !reflect.DeepEqual(sp.Argv, []string{"gemini", "--resume", id}) {
			t.Errorf("%s was reopened with a model nobody recorded for it: %+v", id, sp)
		}
	}
}

// The reviewer's second scenario: two sessions on different models in one folder keep their own.

func TestTwoModelledSessionsInOneFolderKeepTheirOwnModels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	a, _ := startOnModel(Spec{Label: "a", Key: "new-opencode-1", Argv: []string{"opencode"}, Dir: dir}, "acme/secure-large")
	b, _ := startOnModel(Spec{Label: "b", Key: "new-opencode-2", Argv: []string{"opencode"}, Dir: dir}, "acme/secure-small")
	saveWorkspace([]Spec{a, b})
	got := loadWorkspace()
	if len(got) != 2 || !reflect.DeepEqual(got[0].Argv, []string{"opencode", "-m", "acme/secure-large"}) || !reflect.DeepEqual(got[1].Argv, []string{"opencode", "-m", "acme/secure-small"}) {
		t.Fatalf("restored %+v", got)
	}
	// and once each has a session id of its own, through the picker
	recordLaunchModel(Spec{Key: "ses_a", Argv: []string{"opencode"}, Dir: dir, LaunchModel: "acme/secure-large"})
	recordLaunchModel(Spec{Key: "ses_b", Argv: []string{"opencode"}, Dir: dir, LaunchModel: "acme/secure-small"})
	for id, want := range map[string]string{"ses_a": "acme/secure-large", "ses_b": "acme/secure-small", "ses_c": ""} {
		if got := recordedLaunchModel(aiSession{Tool: "opencode", ID: id, Cwd: dir}); got != want {
			t.Errorf("%s: model %q, want %q", id, got, want)
		}
	}
}

// quietNotices keeps notice windows out of whatever tmux server the test can reach, and returns

// what is queued for the person.

// A pane whose key came from the codex claim (a pairing by folder and start time) keeps its model

// in its Spec and never writes a record, however often it is tagged or restored.

func TestAClaimedSpecIsNeverRecorded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const thread = "0199aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee"
	fresh, _ := startOnModel(Spec{Key: "new-codex-1", Argv: []string{"codex", "--full-auto"}, Dir: "/tmp"}, testModel)
	claimed := claimedCodexSpec(fresh, thread)
	if !claimed.Claimed || claimed.LaunchModel != testModel {
		t.Fatalf("claimed spec = %+v", claimed)
	}
	saveWorkspace([]Spec{claimed})
	restored := loadWorkspace()
	if len(restored) != 1 || !restored[0].Claimed || !reflect.DeepEqual(restored[0].Argv[:5], []string{"codex", "resume", thread, "-m", testModel}) {
		t.Fatalf("restored = %+v", restored)
	}
	for _, sp := range []Spec{fresh, claimed, restored[0]} {
		if err := recordLaunchModel(sp); err != nil {
			t.Fatal(err)
		}
	}
	if m := readLaunchModels(); len(m) != 0 {
		t.Fatalf("a claim wrote a record: %+v", m)
	}
	// reopened from the picker, the thread has no model: the claim proved nothing about it
	sp := launcherSpec(aiSession{Tool: "codex", ID: thread, resumeArgv: []string{"codex", "resume", thread}}, nil)
	if sp.LaunchModel != "" || containsStr(sp.Argv, "-m") {
		t.Errorf("picker reopen of a claimed thread = %+v", sp)
	}
}

// A launch that names a different model for a session id replaces its record; --clear removes it.

func TestRecordIsReplacedByALaterLaunchAndCanBeCleared(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := aiSession{Tool: "opencode", ID: "ses_1", Cwd: "/tmp", resumeDir: "/tmp", resumeArgv: []string{"opencode", "--session", "ses_1"}}
	for _, model := range []string{"acme/secure-large", "acme/secure-small"} {
		if err := recordLaunchModel(Spec{Key: "ses_1", Argv: []string{"opencode", "-m", model, "--session", "ses_1"}, LaunchModel: model}); err != nil {
			t.Fatal(err)
		}
		if got := recordedLaunchModel(s); got != model {
			t.Fatalf("after a launch on %s the record is %q", model, got)
		}
	}
	for _, tc := range []struct {
		args      []string
		want, err string
		after     string
	}{
		{nil, "opencode session ses_1 is reopened on acme/secure-small", "", "acme/secure-small"},
		{[]string{"sonnet[1m]"}, "opencode session ses_1 is reopened on sonnet[1m]", "", "sonnet[1m]"},
		{[]string{"bad;id"}, "", `--model "bad;id" is not a model id: character 4 is ';' (U+003B); a model id is ASCII letters, digits and . _ : / @ + = - [ ] only, starting with a letter or digit`, "sonnet[1m]"},
		{[]string{"--clear"}, "opencode session ses_1 has no recorded model now: it is reopened with no model flag", "", ""},
		{nil, "opencode session ses_1 has no recorded model: it is reopened with no model flag", "", ""},
	} {
		got, err := llmsModel(s, tc.args)
		if got != tc.want || (err == nil) != (tc.err == "") || (err != nil && err.Error() != tc.err) {
			t.Errorf("llmsModel(%v) = %q, %v; want %q, %q", tc.args, got, err, tc.want, tc.err)
		}
		if after := recordedLaunchModel(s); after != tc.after {
			t.Errorf("after llmsModel(%v) the record is %q, want %q", tc.args, after, tc.after)
		}
	}
	if _, err := llmsModel(aiSession{Tool: "goose", ID: "g1", resumeArgv: []string{"goose"}}, []string{testModel}); err == nil {
		t.Error("a model was recorded for an engine that cannot be started on one")
	}
}

// Records an earlier build wrote under placeholder keys are dropped by the next write.

// A truncated store is set aside by the FIRST read that finds it, and the person is told once.

// Nothing reads it as "no records" in silence, and no later write can replace it.

// A write that fails is the caller's to know about.

// Writers in one process take the lock; none loses another's record.

// Writers in separate processes (a hook, a menu, a restore all write this file): eight copies of

// this test binary each write ten records at once, and every record is there afterwards.

// TestStoreWriterHelper is one writer process of TestConcurrentStoreWriterProcesses, not a test.

// With no live reading from a session's history, the row shows the model it was started on.

func TestRecordedModelIsShownWithoutALiveReading(t *testing.T) {
	if got := specModel(Spec{Model: "from-history", LaunchModel: testModel}); got != testModel {
		t.Errorf("specModel = %q", got)
	}
	if got := specModel(Spec{Model: "from-history"}); got != "from-history" {
		t.Errorf("specModel with no launch model = %q", got)
	}
	items := []tmuxMenuItem{{paneID: "%1", sessKey: "a", model: specModel(Spec{LaunchModel: testModel})}, {paneID: "%2", sessKey: "b", model: specModel(Spec{LaunchModel: "opus"})}}
	applyMenuStatuses(items, menuStatuses{"%1": {status: "idle"}, "%2": {status: "idle", model: "claude-sonnet-4-5"}})
	if menuModelName(items[0]) != testModel {
		t.Errorf("no live reading: row shows %q, want the recorded model", menuModelName(items[0]))
	}
	if items[1].model != "claude-sonnet-4-5" {
		t.Errorf("a live reading must win over the recorded model, got %q", items[1].model)
	}

	// The picker's detail reads the record where the detail is loaded (detailFor), once.
	t.Setenv("HOME", t.TempDir())
	recordLaunchModel(Spec{Key: "ses_detail_9", Argv: []string{"opencode"}, LaunchModel: testModel})
	s := aiSession{Tool: "opencode", ID: "ses_detail_9", Title: "t"}
	if d := detailFor(s); d.Model != testModel {
		t.Fatalf("detailFor model = %q", d.Model)
	}
	_ = os.Remove(launchModelsPath())
	if out := strings.Join(launcherSessionDetail(&aiMenu{}, gateStyle{tmuxTheme()}, s, 80), "\n"); !strings.Contains(out, testModel) {
		t.Errorf("picker detail does not show the recorded model, or read the store again to paint:\n%s", out)
	}
}
