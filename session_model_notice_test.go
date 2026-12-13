package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var realShowNotices = showNotices

// waitFile reads a file a pane is about to write.

func TestNoticeWindowShowsQueuedNotices(t *testing.T) {
	modelTmux(t, "ptln-test-model7")
	postNotice("first thing; with a semicolon;")
	postNotice("second thing")
	postNotice("second thing") // the same text waiting is not queued twice
	if n := len(pendingNotices()); n != 2 {
		t.Fatalf("%d notices queued, want 2", n)
	}
	if _, shown := realShowNotices(false); shown || tmuxCmd("has-session", "-t", tmuxSessionName).Run() == nil {
		t.Fatal("a notice started the session without being asked to")
	}
	target, shown := realShowNotices(true)
	if !shown || len(pendingNotices()) != 0 {
		t.Fatalf("shown %v, still queued %v", shown, pendingNotices())
	}
	var screen string
	for i := 0; i < 100 && !strings.Contains(screen, "second thing"); i++ {
		time.Sleep(30 * time.Millisecond)
		b, _ := tmuxCmd("capture-pane", "-p", "-t", target).Output()
		screen = string(b)
	}
	for _, want := range []string{"ptln has something to tell you", "first thing; with a semicolon;", "second thing"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the notice window does not show %q:\n%s", want, screen)
		}
	}
	if _, again := realShowNotices(true); again {
		t.Error("an empty queue opened a window")
	}
}

// Fail closed: a spec recorded on a model it cannot be put on is not started. Alone, the open

// fails with the reason; in a set, the others open and the refusal is reported.

func TestBareStartsWhenEverySavedSessionIsRefused(t *testing.T) {
	log := fixtureFake(t)
	t.Setenv("FIXTURE_EMPTY", "1")
	dir := t.TempDir()
	refusedSpec := Spec{Label: "api", Key: "ses_refused", Argv: []string{"goose", "session"}, Dir: dir, LaunchModel: testModel}
	b, _ := json.Marshal([]Spec{refusedSpec})
	if err := os.WriteFile(workspacePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tmuxBarePrepare(); err != nil {
		t.Fatalf("one refused session stopped ptln from starting: %v", err)
	}
	cmds, _ := os.ReadFile(log)
	if !strings.Contains(string(cmds), "new-session -d -P -F #{window_id} -s ptln -n partyline notice") {
		t.Fatalf("no notice window was started:\n%s", cmds)
	}
	if strings.Contains(string(cmds), "goose") {
		t.Fatalf("the refused session was started:\n%s", cmds)
	}
	pages, _ := filepath.Glob(filepath.Join(noticesDir(), "showing-*"))
	if len(pages) != 1 {
		t.Fatalf("notice pages: %v", pages)
	}
	page, _ := os.ReadFile(pages[0])
	for _, want := range []string{`not starting "api": --model is not available for goose`, "It stays in the saved set", workspacePath()} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the notice does not say %q:\n%s", want, page)
		}
	}
	// the next save comes from the live panes, which do not include the refused session
	saveWorkspace([]Spec{{Label: "live", Key: "ses_live", Argv: []string{"opencode", "--session", "ses_live"}, Dir: dir}})
	saved := readWorkspaceFile()
	if len(saved) != 2 || saved[0].Key != "ses_live" || !reflect.DeepEqual(saved[1], refusedSpec) {
		t.Fatalf("saved set = %+v", saved)
	}
	saveWorkspace([]Spec{{Label: "live", Key: "ses_live", Argv: []string{"opencode", "--session", "ses_live"}, Dir: dir}})
	if again := readWorkspaceFile(); len(again) != 2 {
		t.Fatalf("a second save changed the set: %+v", again)
	}
	// once it is open (the same key is live), it is saved once, as the live session
	saveWorkspace([]Spec{{Label: "api", Key: "ses_refused", Argv: []string{"opencode"}, Dir: dir}})
	if now := readWorkspaceFile(); len(now) != 1 || now[0].Argv[0] != "opencode" {
		t.Fatalf("an open session was kept twice: %+v", now)
	}
}

// The phone is told why a session was refused, not to go and look at the engine.

func TestPhoneIsToldWhyASessionWasRefused(t *testing.T) {
	refused := launchRefusals{fmt.Errorf(`not starting "api": --model is not available for goose`)}
	if got := remoteOpenRefusal(refused); got != `not starting "api": --model is not available for goose` {
		t.Errorf("refusal = %q", got)
	}
	if got := remoteOpenRefusal(fmt.Errorf("wrapped: %w", refused)); got != `not starting "api": --model is not available for goose` {
		t.Errorf("wrapped refusal = %q", got)
	}
	if got := remoteOpenRefusal(fmt.Errorf("tmux: exit status 1")); got != "Could not open session; check the engine on the computer" {
		t.Errorf("another failure = %q", got)
	}
}
