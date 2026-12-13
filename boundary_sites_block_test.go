package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each interactive route that starts claude, with a boundary declared elsewhere, hands the
// engine the read block: a stand-in claude records the words it was started with, and they must
// carry the deny rule for the boundary. Removing withReadBlock from any of these routes fails here.

// claudeStandIn puts a claude on PATH that writes its arguments, one per line, to the file it
// returns, and then waits (in a pane) or exits (run directly).
func claudeStandIn(t *testing.T, wait bool) string {
	t.Helper()
	bin := t.TempDir()
	args := filepath.Join(t.TempDir(), "claude-args")
	tail := "exit 0\n"
	if wait {
		tail = "exec sleep 300\n"
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CLAUDE_STANDIN_ARGS\"\n" + tail
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_STANDIN_ARGS", args)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return args
}

// carriesBlock: the words claude was started with deny it repo.
func carriesBlock(t *testing.T, route, words, repo string) {
	t.Helper()
	if !strings.Contains(words, "Read(/"+repo+"/**)") || !strings.Contains(words, `"denyRead":["`+repo+`","`+indexKept()+`","`+mcpKept()+`"]`) {
		t.Errorf("%s started claude without the read block for %s:\n%s", route, repo, words)
	}
}

// tmuxMergeIdentity (every new tab) and reattach (keep-going, the menu's relaunch).
func TestTmuxLaunchesCarryTheReadBlock(t *testing.T) {
	modelTmux(t, "ptln-test-readblock1")
	t.Setenv("PARTYLINE_PANEL_TEST_HELPER", "1") // the pane's `<test binary> _panel-engine claude` runs it
	repo, _, outside := blockFixture(t)
	args := claudeStandIn(t, true)
	pane, err := tmuxMerge([]Spec{{Label: "claude · notes", Key: "new-claude-1", Argv: []string{"claude"}, Dir: outside}})
	if err != nil {
		t.Fatal(err)
	}
	carriesBlock(t, "tmuxMergeIdentity", waitFile(t, args), repo)

	if err := os.Remove(args); err != nil {
		t.Fatal(err)
	}
	tgt := &tmuxSessionTarget{pane: pane}
	tgt.SetPendingReattach(Spec{Label: "claude · notes", Key: "new-claude-1", Argv: []string{"claude", "--continue"}, Dir: outside})
	tgt.drain()
	carriesBlock(t, "reattach", waitFile(t, args), repo)
}

// recoverWithResume, when it starts the engine itself: a session whose folder moved is resumed
// in its new folder, outside the boundary.
func TestRecoverCarriesTheReadBlock(t *testing.T) {
	repo, _, outside := blockFixture(t)
	args := claudeStandIn(t, false)
	transcript := filepath.Join(t.TempDir(), "0199-moved.jsonl")
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "moved-away")
	s := aiSession{Tool: "claude", ID: "0199-moved", Cwd: gone, storePath: transcript, resumeArgv: []string{"claude", "--resume", "0199-moved"}}
	popupProgram(t, func(m formModel) formModel {
		m.ok = true
		if m.kind == formAsk {
			m.answer = outside
		} else {
			m.key = 'd'
		}
		return m
	})
	recoverWithResume(s, "", nil)()
	words, err := os.ReadFile(args)
	if err != nil {
		t.Fatal("the stand-in was not started:", err)
	}
	carriesBlock(t, "recoverWithResume", string(words), repo)
}

// resumeSession (`ptln llms resume`) replaces its process with the engine, so it is run in a
// helper process of this test binary, which execs the stand-in.
func TestResumeSessionCarriesTheReadBlock(t *testing.T) {
	if os.Getenv("PTLN_TEST_RESUME_HELPER") == "1" {
		onMac(t)
		resumeSession(aiSession{Tool: "claude", ID: "0199-resumed", resumeDir: os.Getenv("PTLN_TEST_RESUME_DIR"), resumeArgv: []string{"claude", "--resume", "0199-resumed"}})
		t.Fatal("resumeSession returned")
	}
	repo, _, outside := blockFixture(t)
	args := claudeStandIn(t, false)
	cmd := exec.Command(os.Args[0], "-test.run=^TestResumeSessionCarriesTheReadBlock$")
	cmd.Env = append(os.Environ(), "PTLN_TEST_RESUME_HELPER=1", "PTLN_TEST_RESUME_DIR="+outside, "TMUX=", "TMUX_PANE=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	words, err := os.ReadFile(args)
	if err != nil {
		t.Fatal("the stand-in was not started:", err)
	}
	carriesBlock(t, "resumeSession", string(words), repo)
}

// readBlockElsewhere are the functions that ask the boundary and start something without
// applying the read block themselves, each with where the block is applied instead.
var readBlockElsewhere = map[string]string{
	"ask_mcp.go:panelEngine":       "execs the engine command it is given, which tmuxMergeIdentity or reattach built with the read block already in it",
	"contractor.go:contractorMain": "runs ptln's own loop commands; the engines they start apply the block in runBuilder, runClaudeReviewer and runCodexReviewer",
	"llms_open.go:openInNewTab":    "opens a tab or terminal that runs `ptln llms resume`, and resumeSession applies the block",
}

// Every function that asks the boundary and then starts something applies the read block
// (withReadBlock, the codex profiles, the restricted-run check, the codex job refusal), or is
// listed above with where the block is applied instead.
func TestEveryEngineLaunchAppliesTheReadBlock(t *testing.T) {
	units := scanLaunchUnits(t)
	for name, u := range units {
		where, listed := readBlockElsewhere[name]
		switch {
		case !u.asked() || len(u.sites) == 0:
			if listed {
				t.Errorf("readBlockElsewhere lists %s, which no longer asks the boundary and starts something: remove it", name)
			}
		case len(u.blocks) > 0 && listed:
			t.Errorf("%s applies the read block itself and is also listed (%q): remove it from readBlockElsewhere", name, where)
		case len(u.blocks) == 0 && !listed:
			t.Errorf("%s starts %s without applying the read block. Call withReadBlock (or the codex profile for its role) before the launch, or list it in readBlockElsewhere with where the block is applied", name, strings.Join(u.sites, ", "))
		}
	}
	for name := range readBlockElsewhere {
		if units[name] == nil {
			t.Errorf("readBlockElsewhere lists %s, which the scan no longer finds", name)
		}
	}
	// The interactive routes apply it themselves; each is also shown by a test above.
	for _, name := range []string{"tmux_graduate.go:tmuxMergeIdentity", "tmux_session_target.go:reattach", "llms.go:resumeSession", "recover.go:recoverWithResume"} {
		if u := units[name]; u == nil || len(u.blocks) == 0 {
			t.Errorf("%s does not apply the read block", name)
		}
	}
}
