package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	hookSession = "11111111-1111-4111-8111-111111111111"
	hookNested  = "22222222-2222-4222-8222-222222222222"
)

// stubHook stands in for tmux (the pane TMUX_PANE names) and for the process walk, and counts
// how often the walk is made.
func stubHook(t *testing.T, pane *Spec, panePid, enginePid int) *int {
	t.Helper()
	oldPane, oldPid := hookPane, hookEnginePid
	walks := 0
	hookPane = func() (Spec, int, bool) {
		if pane == nil {
			return Spec{}, 0, false
		}
		return *pane, panePid, true
	}
	hookEnginePid = func() int { walks++; return enginePid }
	t.Cleanup(func() { hookPane, hookEnginePid = oldPane, oldPid })
	return &walks
}

// Claude's prompt hook records the session id on its pane's model, and only on an exact link.
// (The pid comparison is stubbed here; TestHookEnginePidIsTheNearestEngine runs the real walk.)
func TestHookBindsOnlyThePanesOwnSession(t *testing.T) {
	pane := Spec{Key: "new-claude-1", Argv: []string{"claude", "--model", "opus"}, Dir: "/tmp", LaunchModel: "opus"}
	for _, tc := range []struct {
		name, envKey, id string
		pane             *Spec
		enginePid        int
		want             string
		walks            int
	}{
		{"the pane's own session", "new-claude-1", hookSession, &pane, 4100, "opus", 1},
		{"a keep-going relaunch", "new-claude-1·kg", hookSession, &Spec{Key: "new-claude-1·kg", Argv: []string{"claude", "--model", "opus", "--continue"}, LaunchModel: "opus"}, 4100, "opus", 1},
		// A claude started inside the pane's session inherits the key and the pane, but the
		// nearest engine above its hook is itself, not the pane's process.
		{"a nested claude", "new-claude-1", hookNested, &pane, 4177, "", 1},
		{"no engine above the hook", "new-claude-1", hookSession, &pane, 0, "", 1},
		{"a pane with another key", "new-claude-1", hookNested, &Spec{Key: "new-claude-2", Argv: []string{"claude", "--model", "sonnet"}, LaunchModel: "sonnet"}, 4100, "", 0},
		{"a resumed pane: its key is not a placeholder", hookSession, hookNested, &Spec{Key: hookSession, Argv: []string{"claude", "--model", "opus", "--resume", hookSession}, LaunchModel: "opus"}, 4100, "", 0},
		{"no pane key in the environment", "", hookSession, &pane, 4100, "", 0},
		{"no pane", "new-claude-1", hookSession, nil, 4100, "", 0},
		{"not a session id", "new-claude-1", "not-an-id", &pane, 4100, "", 0},
		// every default-model pane: one tmux call, no process walk
		{"a pane started on no model", "new-claude-1", hookSession, &Spec{Key: "new-claude-1", Argv: []string{"claude"}}, 4100, "", 0},
		{"not a claude pane", "new-claude-1", hookSession, &Spec{Key: "new-claude-1", Argv: []string{"codex", "-m", "gpt-5"}, LaunchModel: "gpt-5"}, 4100, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("PARTYLINE_SESSION_KEY", tc.envKey)
			walks := stubHook(t, tc.pane, 4100, tc.enginePid)
			bindHookSession(tc.id)
			if got := recordedLaunchModel(aiSession{Tool: "claude", ID: tc.id}); got != tc.want {
				t.Errorf("model recorded for %s = %q, want %q", tc.id, got, tc.want)
			}
			if m := readLaunchModels(); tc.want == "" && len(m) != 0 {
				t.Errorf("something was recorded: %+v", m)
			}
			if *walks != tc.walks {
				t.Errorf("process walks = %d, want %d", *walks, tc.walks)
			}
		})
	}
}

// A record is not write-once: the same id seen again on the same model costs no walk, and a pane
// relaunched on another model replaces the record.
func TestHookReplacesARecordForADifferentModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_SESSION_KEY", "new-claude-1")
	pane := Spec{Key: "new-claude-1", Argv: []string{"claude", "--model", "opus"}, LaunchModel: "opus"}
	walks := stubHook(t, &pane, 4100, 4100)
	bindHookSession(hookSession)
	bindHookSession(hookSession)
	if *walks != 1 || launchModelOf(hookSession) != "opus" {
		t.Fatalf("walks %d, model %q", *walks, launchModelOf(hookSession))
	}
	pane.Argv, pane.LaunchModel = []string{"claude", "--model", "sonnet"}, "sonnet"
	bindHookSession(hookSession)
	if got := launchModelOf(hookSession); got != "sonnet" {
		t.Fatalf("after a launch on another model the record is %q", got)
	}
}

func TestParseHookPane(t *testing.T) {
	b, _ := json.Marshal(Spec{Key: "new-claude-1", Argv: []string{"claude", "--model", "opus"}, LaunchModel: "opus"})
	enc := base64.StdEncoding.EncodeToString(b)
	if sp, pid, ok := parseHookPane("4100\t" + enc + "\n"); !ok || pid != 4100 || sp.LaunchModel != "opus" {
		t.Errorf("parseHookPane = %+v, %d, %v", sp, pid, ok)
	}
	for _, bad := range []string{"", "4100", "4100\t", "x\t" + enc, "0\t" + enc, "4100\tnot-base64"} {
		if _, _, ok := parseHookPane(bad); ok {
			t.Errorf("parseHookPane(%q) accepted", bad)
		}
	}
}

// The real process walk, on processes this test starts: an engine (the pane's process), a hook
// under it, an engine nested inside it with the same environment, and a hook under that one.
// Each hook reports the engine pid it finds. The pane's hook finds the pane's process; the nested
// hook finds the nested engine, which is not the pane's process, so it is never bound.
func TestHookEnginePidIsTheNearestEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs ps and symlinks")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// engineAncestor recognises an engine by its program name, so the stand-in engine is this
	// test binary under the name "claude".
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(exe, claude); err != nil {
		t.Skip("cannot symlink the test binary:", err)
	}
	cmd := exec.Command(claude, "-test.run=^TestHookTreeHelper$")
	cmd.Env = append(os.Environ(), "PTLN_HOOK_TREE=engine", "PTLN_HOOK_TREE_NEST=1", "PTLN_HOOK_TREE_EXE="+exe, "PTLN_HOOK_TREE_CLAUDE="+claude,
		"PARTYLINE_SESSION_KEY=new-claude-1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper tree: %v\n%s", err, out)
	}
	engines := map[string]int{} // "pane" / "nested" → pid
	hooks := map[int][2]int{}   // parent engine pid → {engine pid found, pane pid it was told}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		switch {
		case len(f) == 3 && f[0] == "ENGINE":
			engines[f[1]], _ = strconv.Atoi(f[2])
		case len(f) == 4 && f[0] == "HOOK":
			parent, _ := strconv.Atoi(f[1])
			found, _ := strconv.Atoi(f[2])
			pane, _ := strconv.Atoi(f[3])
			hooks[parent] = [2]int{found, pane}
		}
	}
	pane, nested := engines["pane"], engines["nested"]
	if pane == 0 || nested == 0 || pane == nested || len(hooks) != 2 {
		t.Fatalf("tree did not run: engines %v hooks %v\n%s", engines, hooks, out)
	}
	if got := hooks[pane]; got[0] != pane || got[1] != pane {
		t.Errorf("the pane's own hook found engine %d (pane process %d)", got[0], pane)
	}
	if got := hooks[nested]; got[0] != nested || got[0] == got[1] {
		t.Errorf("the nested hook found engine %d; it must find the nested engine %d, not the pane's process %d", got[0], nested, pane)
	}
}

// TestHookTreeHelper is the processes of TestHookEnginePidIsTheNearestEngine, not a test.
func TestHookTreeHelper(t *testing.T) {
	mode := os.Getenv("PTLN_HOOK_TREE")
	if mode == "" {
		return
	}
	exe, claude := os.Getenv("PTLN_HOOK_TREE_EXE"), os.Getenv("PTLN_HOOK_TREE_CLAUDE")
	run := func(bin string, env ...string) {
		c := exec.Command(bin, "-test.run=^TestHookTreeHelper$")
		c.Env = append(os.Environ(), env...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		_ = c.Run()
	}
	switch mode {
	case "engine":
		role, panePid := "pane", strconv.Itoa(os.Getpid())
		if p := os.Getenv("PTLN_HOOK_TREE_PANE"); p != "" {
			role, panePid = "nested", p
		}
		fmt.Printf("ENGINE %s %d\n", role, os.Getpid())
		run(exe, "PTLN_HOOK_TREE=hook", "PTLN_HOOK_TREE_PANE="+panePid)
		if os.Getenv("PTLN_HOOK_TREE_NEST") == "1" {
			run(claude, "PTLN_HOOK_TREE=engine", "PTLN_HOOK_TREE_NEST=0", "PTLN_HOOK_TREE_PANE="+panePid)
		}
	case "hook":
		fmt.Printf("HOOK %d %d %s\n", os.Getppid(), hookEnginePid(), os.Getenv("PTLN_HOOK_TREE_PANE"))
	}
	os.Exit(0)
}
