package main

import (
	"fmt"
	"os"
)

// `ptln llms model <session-id> [<model> | --clear]`: read, set or remove the model a session is
// reopened on. The record is otherwise written only when partyline learns a session's id exactly
// (session_model_store.go), so this is how a person corrects one, or gives one to a session of an
// engine that never reports its id.
func llmsModelMain(args []string) {
	if len(args) == 0 || len(args) > 2 {
		fatal(fmt.Errorf("usage: ptln llms model <session-id> [<model> | --clear]"))
	}
	s, ok := matchSession(collectSessions(), args[0])
	if !ok {
		fatal(fmt.Errorf("ptln llms model: no session matches %q (run `ptln llms ls` for ids)", args[0]))
	}
	out, err := llmsModel(s, args[1:])
	if err != nil {
		fatal(err)
	}
	fmt.Fprintln(os.Stdout, out)
}

// llmsModel does the work for one session and returns the line to print.
func llmsModel(s aiSession, args []string) (string, error) {
	name := s.Tool + " session " + short(s.ID, 8)
	switch {
	case len(args) == 0:
		if m := recordedLaunchModel(s); m != "" {
			return name + " is reopened on " + m, nil
		}
		return name + " has no recorded model: it is reopened with no model flag", nil
	case args[0] == "--clear":
		if err := clearLaunchModel(s.ID); err != nil {
			return "", err
		}
		return name + " has no recorded model now: it is reopened with no model flag", nil
	}
	if err := checkSessionModel(s.Tool, args[0]); err != nil {
		return "", err
	}
	if len(s.resumeArgv) == 0 {
		return "", fmt.Errorf("%s cannot be resumed here, so there is nothing to reopen on a model", name)
	}
	if err := setLaunchModel(s.ID, Spec{Argv: s.resumeArgv, Dir: s.resumeDir, LaunchModel: args[0]}); err != nil {
		return "", err
	}
	return name + " is reopened on " + args[0], nil
}
