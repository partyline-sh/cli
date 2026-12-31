package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// Listing is read-only: it tags no pane and writes no settings. A local shell is shown by its
// pane, and gets its stable id when the person turns that pane on.
func TestPhoneLocalShellAccessIdentity(t *testing.T) {
	tmuxTestServer(t, "ptln-review-local-shell")
	// The same local entry point serves new shells and pre-upgrade shells without keys.
	if _, err := tmuxShellWindow(); err != nil {
		t.Fatal(err)
	}
	rows := remoteSessionInventory()
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	pane := rows[0]["pane"]
	options := func() string {
		out, _ := tmuxCmd("show-options", "-p", "-t", pane).Output()
		return string(out)
	}
	before := options()
	var first bytes.Buffer
	if err := remoteAccess(nil, &first); err != nil {
		t.Fatal(err)
	}
	line := "off\tshell (whole account, every paired phone)\t" + rows[0]["title"] + "\t" + filepath.Base(rows[0]["folder"]) + "\ttab 0 pane " + pane + "\tterminal:" + pane + "\n"
	if !strings.Contains(first.String(), line) || options() != before {
		t.Fatalf("listing: %q, pane options %q then %q", first.String(), before, options())
	}
	if _, err := os.Stat(settingsPath()); !os.IsNotExist(err) {
		t.Fatal("listing wrote settings", err)
	}
	if remotePaneAccess(pane) == nil {
		t.Fatal("listing granted access")
	}
	var result bytes.Buffer
	if err := remoteAccess([]string{"on", "terminal:" + pane}, &result); err != nil {
		t.Fatal(err)
	}
	id := remoteRowID(remoteSessionInventory()[0])
	if !strings.HasPrefix(id, "terminal:local-") || result.String() != "Pane "+pane+" is "+id+".\nPhone access on for "+id+".\n"+remoteShellWarning {
		t.Fatal(id, result.String())
	}
	if err := remotePaneAccess(pane); err != nil {
		t.Fatal(err)
	}
	var again bytes.Buffer
	if err := remoteAccess(nil, &again); err != nil || !strings.Contains(again.String(), "on\tshell (whole account, every paired phone)\t") || !strings.Contains(again.String(), "\t"+id+"\n") {
		t.Fatal(again.String(), err)
	}
	// The same id survives a child/terminal process restart.
	if b, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "sleep", "60").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	if got := remoteRowID(remoteSessionInventory()[0]); got != id {
		t.Fatal(got, id)
	}
	// Turning the pane off by its number finds the same id; the pane keeps its record.
	if err := remoteAccess([]string{"off", "terminal:" + pane}, io.Discard); err != nil || remotePaneAccess(pane) == nil {
		t.Fatal("off by pane", err)
	}
}

func TestPhoneDetectedDuplicateRefusesBeforeLaunch(t *testing.T) {
	tmuxTestServer(t, "ptln-review-detected-duplicate")
	_, phone := remoteInputFixture(t)
	id := "11111111-1111-1111-1111-111111111111"
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	byTTY := map[string][]agentProcess{}
	for i := 0; i < 2; i++ {
		pane := openTagged(t, Spec{Key: fmt.Sprintf("terminal:duplicate-%d", i), Argv: []string{"bash"}})
		meta, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{pane_tty}").Output()
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(meta))
		p := parseAgentProcesses(f[0] + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + f[0] + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
		p[1].argv = []string{"claude", "--resume", id}
		byTTY[f[1]] = p
	}
	readAgentProcesses = func(tty string) ([]agentProcess, error) { return byTTY[tty], nil }
	chooseRemoteAccess(t, "claude:"+id)
	// Deliberately unlaunchable: the ambiguity must be reported before readiness or launch.
	saveLauncherCache([]aiSession{{ID: id, Tool: "claude"}})
	status, reason, data := remoteSessionControl(phone, remote.Message{Type: "session_open", Data: map[string]string{"key": id, "engine": "claude"}}, time.Now())
	if status != "refused" || reason != errRemoteAmbiguous.Error() || data != nil {
		t.Fatal(status, reason, data)
	}
	if got := remoteSessionPanes()["claude:"+id]; got != "ambiguous" {
		t.Fatal(got)
	}
}

func TestPhoneContractorRejectsTerminalOwner(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, engine := range []string{"terminal", "pane", "phone"} {
		for _, key := range []string{"chosen", "new"} {
			run := &loopRun{ID: "abc123", SessionEngine: engine, Session: []string{key}}
			if err := run.save(loopEvent{}); err != nil {
				t.Fatal(err)
			}
			if got := remoteContractorOwner(&contractor{Loop: run.ID}); got != "" {
				t.Fatal(got)
			}
			if got := remoteContractorOwner(&contractor{Parent: engine + ":" + key}); got != "" {
				t.Fatal(got)
			}
			run.SessionEngine, run.Session = "codex", []string{engine + ":" + key}
			if err := run.save(loopEvent{}); err != nil {
				t.Fatal(err)
			}
			if got := remoteContractorOwner(&contractor{Loop: run.ID}); got != "" {
				t.Fatal(got)
			}

		}
	}

}

func TestPhoneTemporaryPolicyEvidence(t *testing.T) {
	tmuxTestServer(t, "ptln-review-policy-evidence")
	pane := openTagged(t, Spec{Key: "terminal:chosen", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "terminal:chosen")
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	readAgentProcesses = func(string) ([]agentProcess, error) { return nil, errors.New("stand-in ps failure") }
	if err := remoteTopicAccess(pane); err == nil || !remoteTemporary(err) {
		t.Fatal(err)
	}
	if err := os.Remove(settingsPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(settingsPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := remoteTopicAccess("chat"); err == nil || !remoteTemporary(err) {
		t.Fatal(err)
	}
}
