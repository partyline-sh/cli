package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCodexClaimOfAHandStartedThreadRecordsNothing(t *testing.T) {
	modelTmux(t, "ptln-test-model2")
	dir := t.TempDir()
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "--", "sleep", "300").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	launch := time.Now()
	key := fmt.Sprintf("new-codex-%d", launch.UnixNano())
	tagTmuxPane(pane, Spec{Label: "codex", Key: key, Argv: []string{"codex", "-m", "gpt-5"}, Dir: dir, LaunchModel: "gpt-5"})

	const hand = "0199aaaa-bbbb-7ccc-8ddd-eeeeeeeeeeee"
	room := chatRoom{Members: []chatMember{{Key: key, Engine: "codex"}}}
	room.claimCodexPlaceholders(
		[]chatPane{{ID: pane, Key: key, Engine: "codex", Cwd: dir}},
		[]codexThread{{ID: hand, Cwd: dir, Started: launch.Add(3 * time.Second)}})

	// the claim did pair them (this is the existing behaviour the store must not trust)
	sp, _ := paneSpec(pane)
	if room.Members[0].Key != hand || sp.Key != hand || !sp.Claimed {
		t.Fatalf("the claim did not run as expected: member %q pane %+v", room.Members[0].Key, sp)
	}
	// the pane keeps its own model, for restore and reattach
	if sp.LaunchModel != "gpt-5" || !reflect.DeepEqual(sp.Argv, []string{"codex", "resume", hand, "-m", "gpt-5"}) {
		t.Fatalf("claimed pane = %+v", sp)
	}
	if m := readLaunchModels(); len(m) != 0 {
		t.Fatalf("the claim wrote a record: %+v", m)
	}
	// a workspace save and a retag of the restored spec write nothing either
	saveWorkspace(tmuxWorkspaceSpecs())
	for _, restored := range loadWorkspace() {
		tagTmuxPane(pane, restored)
	}
	if m := readLaunchModels(); len(m) != 0 {
		t.Fatalf("restoring a claimed pane wrote a record: %+v", m)
	}
	reopened := launcherSpec(aiSession{Tool: "codex", ID: hand, Cwd: dir, resumeDir: dir, resumeArgv: []string{"codex", "resume", hand}}, nil)
	if reopened.LaunchModel != "" || containsStr(reopened.Argv, "-m") {
		t.Fatalf("the hand-started thread was reopened with a model: %+v", reopened)
	}
}

func TestTmuxModelIDWithBracketsReachesTheProgram(t *testing.T) {
	refused := modelTmux(t, "ptln-test-model5")
	args := os.Getenv("OPENCODE_ARGS")
	if _, err := tmuxMerge([]Spec{{Label: "first", Key: "new-opencode-1", Argv: []string{"opencode"}, Dir: t.TempDir(), LaunchModel: "opus[1m]"}}); err != nil {
		t.Fatal(err)
	}
	if got := waitFile(t, args); got != "-m\nopus[1m]\n" {
		t.Fatalf("new session: the program got %q", got)
	}
	_ = os.Remove(args)
	pane, err := tmuxMerge([]Spec{{Label: "second", Key: "new-opencode-2", Argv: []string{"opencode"}, Dir: t.TempDir(), LaunchModel: "sonnet[1m]"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitFile(t, args); got != "-m\nsonnet[1m]\n" {
		t.Fatalf("new window: the program got %q", got)
	}
	_ = os.Remove(args)
	tgt := &tmuxSessionTarget{pane: pane}
	tgt.SetPendingReattach(Spec{Label: "second", Key: "ses_2", Argv: []string{"opencode", "--session", "ses_2"}, LaunchModel: tgt.ActiveLaunchModel()})
	tgt.drain()
	if got := waitFile(t, args); got != "-m\nsonnet[1m]\n--session\nses_2\n" {
		t.Fatalf("respawn: the program got %q", got)
	}
	if sp, _ := paneSpec(pane); sp.LaunchModel != "sonnet[1m]" || len(*refused) != 0 {
		t.Fatalf("pane spec %+v, refused %q", sp, *refused)
	}
}

func TestTmuxPaneStartsInAFolderWithAFormatInItsName(t *testing.T) {
	modelTmux(t, "ptln-test-model6")
	dir := filepath.Join(t.TempDir(), "dir#{session_name}x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	out := filepath.Join(t.TempDir(), "pwd")
	script := `pwd -P > "$0"; exec sleep 300`
	for _, key := range []string{"k1", "k2"} { // new-session, then new-window
		_ = os.Remove(out)
		if _, err := tmuxMerge([]Spec{{Label: key, Key: key, Argv: []string{"sh", "-c", script, out}, Dir: dir}}); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(waitFile(t, out)); got != want {
			t.Fatalf("%s started in %q, want %q", key, got, want)
		}
	}
	_ = os.Remove(out)
	tgt := &tmuxSessionTarget{pane: remotePaneForKey("k2")}
	tgt.SetPendingReattach(Spec{Label: "k2", Key: "k2", Argv: []string{"sh", "-c", script, out}, Dir: dir})
	tgt.drain()
	if got := strings.TrimSpace(waitFile(t, out)); got != want {
		t.Fatalf("respawn started in %q, want %q", got, want)
	}
	if got := tmuxDir("/a/b#c##d"); got != "/a/b##c####d" {
		t.Errorf("tmuxDir = %q", got)
	}
}

func TestTmuxPaneCommandKeepsATrailingSemicolon(t *testing.T) {
	modelTmux(t, "ptln-test-model4")
	out := filepath.Join(t.TempDir(), "args")
	script := `printf '%s\n' "$@" > "$0"; exec sleep 300`
	for _, step := range []struct {
		name string
		open func() (string, error)
	}{
		{"new session", func() (string, error) {
			return tmuxMerge([]Spec{{Label: "work;", Key: "k1", Argv: []string{"sh", "-c", script, out, "one;", "kill-server", `two\;`, ";"}, Dir: t.TempDir()}})
		}},
		{"new window", func() (string, error) {
			return tmuxMerge([]Spec{{Label: "more;", Key: "k2", Argv: []string{"sh", "-c", script, out, "one;", "kill-server", `two\;`, ";"}, Dir: t.TempDir()}})
		}},
		{"respawn", func() (string, error) {
			tgt := &tmuxSessionTarget{pane: remotePaneForKey("k2")}
			tgt.SetPendingReattach(Spec{Label: "again;", Key: "k2", Argv: []string{"sh", "-c", script, out, "one;", "kill-server", `two\;`, ";"}})
			tgt.drain()
			return tgt.pane, nil
		}},
	} {
		_ = os.Remove(out)
		pane, err := step.open()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		var got []byte
		for i := 0; i < 100 && len(got) == 0; i++ {
			time.Sleep(30 * time.Millisecond)
			got, _ = os.ReadFile(out)
		}
		if want := "one;\nkill-server\ntwo\\;\n;\n"; string(got) != want {
			t.Fatalf("%s: the pane command got %q, want %q", step.name, got, want)
		}
		if tmuxCmd("has-session", "-t", tmuxSessionName).Run() != nil {
			t.Fatalf("%s: the words after `;` ran as a tmux command and killed the server", step.name)
		}
		if name, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{@ptln_key}").Output(); strings.TrimSpace(string(name)) == "" {
			t.Fatalf("%s: the pane was not tagged", step.name)
		}
	}
}

func TestTmuxLiteralArgs(t *testing.T) {
	in := []string{"new-window", "-n", "a;", "--", "x", ";", `y\;`, "z;z", ""}
	want := []string{"new-window", "-n", `a\;`, "--", "x", `\;`, `y\\;`, "z;z", ""}
	if got := tmuxLiteralArgs(in); !reflect.DeepEqual(got, want) {
		t.Errorf("tmuxLiteralArgs = %q, want %q", got, want)
	}
	if in[2] != "a;" {
		t.Error("the caller's slice was modified")
	}
}
