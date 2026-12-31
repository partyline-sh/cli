package main

import (
	"fmt"
	"path/filepath"
	"slices"

	eng "partyline.sh/partyline/internal/engine"
)

// A first message for a session that is just being started (Spec.FirstPrompt): the task of the
// menu's new-session form, for an engine whose prompt partyline cannot type into. It is written
// on the command of the one start that tmuxMergeIdentity makes and nowhere else: Spec.Argv never
// holds it and the field is never saved, so a restore, a reattach or a resume of the session
// starts the engine without it. While that first process runs, the text is in its arguments,
// where `ps` on this machine can read it.

// withFirstPrompt is the launch command argv with sp's first message on it, as one argument
// straight after the program. Nothing between partyline and the engine is a shell.
func withFirstPrompt(sp Spec, argv []string) ([]string, error) {
	if sp.FirstPrompt == "" {
		return argv, nil
	}
	if len(argv) == 0 || len(sp.Argv) == 0 || filepath.Base(argv[0]) != filepath.Base(sp.Argv[0]) {
		return nil, fmt.Errorf("not starting %q: its first message cannot be put on a command that is not the engine's own", sp.Label)
	}
	arg, err := eng.FirstPromptArg(filepath.Base(argv[0]), sp.FirstPrompt)
	if err != nil {
		return nil, fmt.Errorf("not starting %q: %v", sp.Label, err)
	}
	return slices.Insert(slices.Clone(argv), 1, arg), nil
}
