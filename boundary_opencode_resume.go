package main

import (
	"fmt"
	"os"

	eng "partyline.sh/partyline/internal/engine"
)

// opencode commands in a boundary that do not start a fresh session on the project's model.
//
// attach, serve and web reach a session served elsewhere, or serve this one to whatever connects:
// neither is the session partyline decides here, so they are refused. --continue and --session
// resume a session that already has a model of its own, which the project's file does not
// decide (the start model was measured only for a new session): its most recent model is read
// from opencode's store (llms_opencode_model.go), and the command is refused when that model is
// not allowed or cannot be read.

// boundaryOpencodeResumeRule is the rule that refuses the opencode command argv, started in
// start, inside b; "" when it is neither a server subcommand nor a resume, or resumes an
// allowed model.
func boundaryOpencodeResumeRule(b *boundary, argv []string, start string) string {
	if sub := eng.OpencodeServerSubcommand(argv); sub != "" {
		return fmt.Sprintf("`opencode %s` serves a session or attaches to one served elsewhere, which is not the session partyline decides, and inside the boundary %s it is not started", sub, b.Path)
	}
	resumes, id, doubt := eng.OpencodeResumes(argv)
	switch {
	case !resumes:
		return ""
	case doubt != "":
		return fmt.Sprintf("its command resumes an opencode session it does not name in a way partyline can read (%s), and inside the boundary %s a resumed session's model must be read first", doubt, b.Path)
	}
	which := "the most recent opencode session in " + start
	if id != "" {
		which = "the opencode session " + id
	}
	home, _ := os.UserHomeDir()
	model := opencodeSessionModel(home, id, start)
	switch {
	case model == "":
		return fmt.Sprintf("its command resumes %s, whose model cannot be read from opencode's store, and the boundary %s allows %s", which, b.Path, listed("the model", b.Models))
	case !b.allowsModel(model):
		return fmt.Sprintf("its command resumes %s, which last ran on %s, and the boundary %s allows %s", which, model, b.Path, listed("the model", b.Models))
	}
	return ""
}
