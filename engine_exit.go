package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// An engine that exits on its own does not take its tab with it.
//
// Codex updates itself: on start it offers the update, runs the package manager and then exits
// ("Update ran successfully! Please restart Codex."), with status 0. A tmux pane closes when its
// program does, and the window-unlinked hook then saves the workspace without it, so the tab, its
// name and its conversation were gone. Partyline-managed session panes (those with a session key)
// are now started with remain-on-exit, and tmux's pane-died hook runs tmuxPaneDied, which applies
// this rule:
//
//   - Closed through Partyline (x in the menu, a boundary restart, the phone): Partyline kills the
//     pane itself, which tmux does not report as a death. It closes as before.
//   - The engine exited with status 0, no signal, and its screen does not say it updated: the
//     person ended it (/exit, ctrl-d twice). The pane is closed, as before.
//   - Anything else (a non-zero status, a signal, or an update notice on the screen): the pane
//     stays, with its Spec (name, conversation, folder, model, boundary rules), and shows
//     the engine's last lines (its error) and
//     "<engine> exited (code N). ⏎ resume this conversation · x close". ⏎ starts the same
//     conversation again through the same launch as a restore; the engine is looked up on PATH at
//     that moment, so an update just installed is the binary that runs. x closes the pane.

// engineUpdateMarkers are words an engine prints when it exits after updating itself.
var engineUpdateMarkers = []string{"Update ran successfully", "Please restart Codex", "Relaunch Codex", "restart to use the new version"}

// engineExitIntended is whether an engine's exit was the person ending it (see above).
func engineExitIntended(status, signal int, screen string) bool {
	if status != 0 || signal != 0 {
		return false
	}
	for _, m := range engineUpdateMarkers {
		if strings.Contains(screen, m) {
			return false
		}
	}
	return true
}

// engineExitWords is how the prompt names the exit.
func engineExitWords(engine string, status, signal int) string {
	if signal != 0 {
		return fmt.Sprintf("%s exited (signal %d)", engine, signal)
	}
	return fmt.Sprintf("%s exited (code %d)", engine, status)
}

// engineExitPrompt is the command the pane runs instead of its exited engine. A variable so a test
// can stand in for this binary.
var engineExitPrompt = func(pane, words, last string) []string {
	return []string{selfExe(), "_engine-exited", pane, words, last}
}

// engineLastLines is the end of a failed engine's screen: its own error, which the prompt that
// replaces the pane would otherwise push out of sight.
func engineLastLines(screen string) string {
	var lines []string
	for _, l := range strings.Split(screen, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "Pane is dead") {
			lines = append(lines, termSafe(l))
		}
	}
	return strings.Join(lines[max(0, len(lines)-4):], "\n")
}

// tagRemainOnExit keeps a session pane on screen when its engine exits, for tmuxPaneDied.
func tagRemainOnExit(pane string, sp Spec) {
	if sp.Key != "" && pane != "" {
		_ = tmuxCmd("set-option", "-p", "-t", pane, "remain-on-exit", "on").Run()
	}
}

// tmuxPaneDied is the pane-died hook: a session pane's program exited.
func tmuxPaneDied(pane string) {
	if !uiPaneID.MatchString(pane) {
		return
	}
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_dead}\t#{pane_dead_status}\t#{pane_dead_signal}\t#{@ptln_exit_prompt}\t#{@ptln_spec}").Output()
	if err != nil {
		return
	}
	f := strings.SplitN(strings.TrimRight(string(out), "\n"), "\t", 5)
	if len(f) != 5 || f[0] != "1" {
		return
	}
	status, _ := strconv.Atoi(f[1])
	signal, _ := strconv.Atoi(f[2])
	sp, ok := decodePaneSpec(f[4])
	if f[3] != "" {
		return // the prompt itself ended without a choice: the pane stays, restorable
	}
	screen, _ := tmuxCmd("capture-pane", "-p", "-t", pane, "-S", "-40").Output()
	if !ok || engineExitIntended(status, signal, string(screen)) {
		_ = tmuxCmd("kill-pane", "-t", pane).Run()
		return
	}
	engine := sp.Engine
	if engine == "" {
		engine = filepath.Base(sp.Argv[0])
	}
	_ = tmuxCmd("set-option", "-p", "-t", pane, "@ptln_exit_prompt", "1").Run()
	args := append([]string{"respawn-pane", "-t", pane, "--"}, engineExitPrompt(pane, engineExitWords(engine, status, signal), engineLastLines(string(screen)))...)
	_ = tmuxCmd(tmuxLiteralArgs(args)...).Run()
}

// engineExitedMain is the prompt shown in a pane whose engine exited: ⏎ resumes, x closes.
func engineExitedMain(args []string) error {
	if len(args) < 2 || len(args) > 3 || !uiPaneID.MatchString(args[0]) {
		return fmt.Errorf("usage: ptln _engine-exited <pane> <what happened> [<its last lines>]")
	}
	pane, what := args[0], termSafe(args[1])
	if len(args) == 3 {
		for _, l := range strings.Split(args[2], "\n") {
			if l != "" {
				fmt.Printf("%s\r\n", termSafe(l))
			}
		}
	}
	fmt.Printf("\r\n%s. ⏎ resume this conversation · x close\r\n", what)
	if state, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
		defer func() { _ = term.Restore(int(os.Stdin.Fd()), state) }()
	}
	buf := make([]byte, 1)
	for {
		if n, err := os.Stdin.Read(buf); err != nil || n == 0 {
			return nil
		}
		switch buf[0] {
		case '\r', '\n':
			fmt.Print("resuming…\r\n")
			// Run by the server, not here: the respawn ends this process.
			run := shQuote(selfExe()) + " tmux --resume-pane " + pane
			if err := tmuxCmd("run-shell", "-b", run).Run(); err != nil {
				fmt.Printf("could not resume: %v\r\n", err)
				continue
			}
			time.Sleep(time.Minute) // the respawn replaces this process long before
			return nil
		case 'x', 'X':
			return tmuxCmd("kill-pane", "-t", pane).Run()
		}
	}
}

// tmuxResumePane starts a dead pane's conversation again from its Spec.
func tmuxResumePane(pane string) error {
	sp, ok := paneSpec(pane)
	if !ok {
		return fmt.Errorf("pane %s has no session to resume", pane)
	}
	sp = resumableSpec(sp, tmuxHeldKeys())
	_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, "@ptln_exit_prompt").Run()
	return (&tmuxSessionTarget{pane: pane}).reattach(&sp)
}

// resumableSpec is sp set to reopen its own conversation: a Codex under its launch placeholder is
// paired with its thread, a Claude under one continues the folder's latest conversation.
func resumableSpec(sp Spec, held map[string]bool) Spec {
	if id := codexPaneThread(sp, held); id != "" {
		carrySessionName(sp.Key, id)
		return claimedCodexSpec(sp, id)
	}
	if placeholderKey(sp.Key) && len(sp.Argv) > 0 {
		sp.Argv = carryConversation(filepath.Base(sp.Argv[0]), sp.Argv)
	}
	return sp
}
