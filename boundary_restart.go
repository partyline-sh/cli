package main

import (
	"fmt"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// Restarting a running session on the same conversation, from the ctrl-\ menu's boundary
// screens. The pane's own spec is relaunched through the menu's relaunch path (reattach), so the
// launch is asked of the boundary and given the read block like every other. What a restart
// cannot keep is said, never guessed: an engine whose conversation partyline cannot resume, or
// a session whose conversation id it does not know, is not restarted (boundaryResumeArgv).

// boundaryResumeArgv is argv put back on the conversation key, keeping every other flag; "" for
// why when it cannot be.
func boundaryResumeArgv(engine string, argv []string, key string) (out []string, why string) {
	if len(argv) == 0 {
		return nil, "partyline has no command for it"
	}
	switch engine {
	case "claude", "codex":
		if !nativeSessionID(key) {
			return nil, "its conversation id is not known"
		}
		if engine == "claude" {
			return claudeResumeArgv(argv, key)
		}
		return codexResumeArgv(argv, key)
	case "opencode":
		if resumes, id, _ := eng.OpencodeResumes(argv); resumes && id == key {
			return argv, ""
		}
		if !strings.HasPrefix(key, "ses_") {
			return nil, "its opencode session id is not known"
		}
		if resumes, _, _ := eng.OpencodeResumes(argv); resumes {
			return nil, "its command already resumes another way"
		}
		return append(append([]string{}, argv...), "--session", key), ""
	}
	return nil, "partyline cannot resume a " + engine + " conversation"
}

// menuConversation is the row's conversation id: the engine's own id recorded on the pane, else
// the spec's key.
func menuConversation(it tmuxMenuItem) string {
	if it.nativeID != "" {
		return it.nativeID
	}
	return it.sessKey
}

// boundaryRestartSpec is the spec a row is restarted with: its own, on its conversation and on
// the model it is on (model, "" to leave the spec's).
func boundaryRestartSpec(sp Spec, it tmuxMenuItem, model string) (Spec, error) {
	argv, why := boundaryResumeArgv(menuEngine(it), sp.Argv, menuConversation(it))
	if why != "" {
		return sp, fmt.Errorf("not restarted: %s", why)
	}
	sp.Argv = argv
	if model != "" && menuEngine(it) != "opencode" { // opencode takes its model from its project file
		sp.LaunchModel = model
	}
	return prepareLaunchSpec(sp), nil
}

// menuRestart restarts a row's session through reattach. A variable so a test can stand in.
var menuRestart = func(it tmuxMenuItem, model string) error {
	if err := menuSameSession(it, "restarted"); err != nil {
		return err
	}
	sp, ok := paneSpec(it.paneID)
	if !ok {
		return fmt.Errorf("not restarted: tab %s has no recorded launch", it.num)
	}
	spec, err := boundaryRestartSpec(sp, it, model)
	if err != nil {
		return err
	}
	// The menu is on screen: a refusal comes back to it as a line, not to stderr or a notice
	// about the saved set. Nothing was restarted, so the session runs on as it was.
	if err := (&tmuxSessionTarget{pane: it.paneID, quiet: true}).reattach(&spec); err != nil {
		return fmt.Errorf("not restarted, still running as it was: %s", firstLineOf(err.Error()))
	}
	return nil
}

// menuClose closes a row's pane, as the menu's x does, and names its window for what is left.
var menuClose = func(it tmuxMenuItem) error {
	if err := menuSameSession(it, "closed"); err != nil {
		return err
	}
	win := ""
	if out, err := tmuxCmd("display-message", "-p", "-t", it.paneID, "#{window_id}").Output(); err == nil {
		win = strings.TrimSpace(string(out))
	}
	if out, err := tmuxCmd("kill-pane", "-t", it.paneID).CombinedOutput(); err != nil {
		return fmt.Errorf("tab %s was not closed: %s", it.num, firstLineOf(string(out)))
	}
	if win != "" {
		tmuxRenameForPanes(win)
	}
	return nil
}

// restartNote is what the confirmation says a restart keeps, from the command the pane recorded
// (the one boundaryRestartSpec rewrites, once the pane is checked to be the same session).
func restartNote(it tmuxMenuItem, model string) (note string, ok bool) {
	if _, why := boundaryResumeArgv(menuEngine(it), it.argv, menuConversation(it)); why != "" {
		return why, false
	}
	switch {
	case menuEngine(it) == "opencode": // started with no model flag: the project file decides
		return "same conversation, on the model its opencode.json names", true
	case model == "":
		return "same conversation, on the engine's own default model (its model is not known here)", true
	}
	return "same conversation, on " + shortModel(model), true
}
