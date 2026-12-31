package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The one launch check. Every path that starts an engine, in a pane or headless, calls
// boundaryAllowsLaunch before it does; TestEveryLaunchSiteAsksTheBoundary fails when a launch is
// added without it. Membership and matching are the declare step's (boundaryFor, allowsEngine,
// allowsModel); nothing here decides what is inside a boundary or what matches.
//
// With no boundaries file, no last-good list and no marker in the repository, the check runs no
// git, changes nothing and refuses nothing.

// boundaryRefusal is a launch a boundary did not allow: what was refused, the rule that refused
// it, and the command that shows the rule (already in the rule, when membership itself could not
// be answered).
type boundaryRefusal struct{ what, rule, show string }

func (r *boundaryRefusal) Error() string {
	if r.show == "" {
		return "not starting " + r.what + ": " + r.rule
	}
	return "not starting " + r.what + ": " + r.rule + ". " + r.show
}

// launchCwd is this process's folder, where a launch with no folder of its own starts. A
// variable because not every system fails for a folder that was removed, and a test needs one.
var launchCwd = os.Getwd

// boundaryAllowsLaunch refuses sp when a boundary it would work in does not allow it. The
// directories asked about are the copy's source repository (sp.Source), the folder it starts in,
// and every directory its own flags name (codex --cd, --add-dir, a directory given to opencode).
// A session that names no model is put on the boundary's default model, which is why sp is a
// pointer: what is started is *sp afterwards.
//
// Where membership cannot be answered (an unreadable boundaries file, a marker with no policy,
// git that cannot be asked, a folder that is gone) the launch is refused.
func boundaryAllowsLaunch(sp *Spec) error {
	what := specName(*sp)
	if sp.Run != "" {
		what = sp.Label
	}
	dir := sp.Dir
	if dir == "" {
		cwd, err := launchCwd()
		if err != nil {
			if !boundariesDeclared() {
				return nil
			}
			return &boundaryRefusal{what: what, rule: fmt.Sprintf("the folder it would start in cannot be found (%v), so whether it is in a boundary is unknown. `ptln boundary ls` lists the boundaries", err)}
		}
		dir = cwd
	}
	// launchDirs (boundary_protect.go) lists the same directories for the read block; a change
	// to which directories a launch works in is made in both.
	dirs := []string{dir}
	if sp.Source != "" {
		dirs = []string{sp.Source, dir}
	}
	if len(sp.Argv) > 0 {
		dirs = append(dirs, eng.SessionDirs(filepath.Base(sp.Argv[0]), sp.Argv, dir)...)
	}
	var asked []string
	for _, d := range dirs {
		b, err := boundaryFor(d)
		if err != nil {
			return &boundaryRefusal{what: what, rule: err.Error()}
		}
		if b == nil || containsString(asked, b.Path) {
			continue
		}
		asked = append(asked, b.Path)
		if rule := boundaryRule(b, sp, d); rule != "" {
			return &boundaryRefusal{what: what, rule: rule, show: "`ptln boundary check " + d + "` shows the boundary"}
		}
	}
	if len(asked) == 0 && sp.Run == "" {
		boundaryWarnContains(what, dir) // outside every boundary, but one may lie beneath it
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// boundaryRule is b's rule that refuses sp, which works in dir, or "". It is where a session
// that names no model is put on the default model.
func boundaryRule(b *boundary, sp *Spec, dir string) string {
	if rule := boundaryRefusesUnattended(b, sp, dir); rule != "" {
		return rule
	}
	if sp.Run == "" && plainShell(sp.Argv) {
		return "" // a shell starts no model; what is typed into it is the person's own
	}
	program := ""
	if len(sp.Argv) > 0 {
		program = filepath.Base(sp.Argv[0])
	}
	engine, known := eng.ForProgram(program)
	switch {
	case !known:
		return fmt.Sprintf("%q is not an engine partyline knows, and the boundary %s allows %s", program, b.Path, listed("the engine", b.engineChoices()))
	case !b.allowsEngine(engine.Name):
		why := ""
		if b.EnginesMode == policyAny {
			why = ": " + boundaryEngineReason(engine.Name)
		}
		return fmt.Sprintf("the boundary %s allows %s, and %s is not one of them%s", b.Path, listed("the engine", b.engineChoices()), engine.Name, why)
	case len(engine.ModelFlags) == 0:
		return fmt.Sprintf("partyline has no confirmed way to set the model of %s, and the boundary %s allows %s", engine.Name, b.Path, modelPolicyText(b))
	}
	if rule := boundaryRefusesSharing(b, engine.Name, sp.Argv); rule != "" {
		return rule
	}
	if doubt := eng.UnmanagedModelIn(sp.Dir, program, sp.Argv); doubt != "" {
		return fmt.Sprintf("its command sets a model, or where the model is served from, in a way partyline did not choose or cannot read (%s), and the boundary %s allows %s", doubt, b.Path, modelPolicyText(b))
	}
	if engine.Name == "opencode" {
		// Its interactive session takes its model from the project's own file (boundary_opencode.go).
		if rule, decided := boundaryOpencodeRule(b, sp, dir); decided {
			return rule
		}
	}
	model, named := eng.ArgvModelIn(sp.Dir, program, sp.Argv)
	switch {
	case named:
	case b.DefaultModel == "" && b.ModelsMode == policyAny:
		return ""
	case b.DefaultModel == "":
		return fmt.Sprintf("it names no model and the boundary %s has no default model; name one with --model (it allows %s)", b.Path, modelPolicyText(b))
	case sp.Run != "":
		// The default model is put on a session's command by the path `ptln new --model` uses
		// (startOnModel, eng.WithSessionModel). A run nobody sits in is built another way, so it
		// is not given a model it did not name.
		return fmt.Sprintf("it names no model, and partyline puts the default model of the boundary %s only on a session", b.Path)
	default:
		onDefault, err := startOnModel(*sp, b.DefaultModel)
		if err != nil {
			return fmt.Sprintf("it could not be put on the default model of the boundary %s (%v)", b.Path, err)
		}
		*sp, model = onDefault, b.DefaultModel
	}
	if !b.allowsModel(model) {
		return fmt.Sprintf("the boundary %s allows %s, and %s matches none of them", b.Path, modelPolicyText(b), model)
	}
	return ""
}

// plainShell: argv is a login or interactive shell with nothing to run. It is not an engine and
// is not launched through an engine's slot; `sh -c <command>` is not a plain shell.
func plainShell(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	switch strings.TrimPrefix(filepath.Base(argv[0]), "-") {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh", "csh":
	default:
		return false
	}
	for _, a := range argv[1:] {
		if a != "-l" && a != "-i" && a != "--login" {
			return false
		}
	}
	return true
}

// boundariesDeclared reports whether the boundaries file declares anything, or cannot be read:
// false is the state in which nothing is refused for want of an answer.
func boundariesDeclared() bool {
	set := loadBoundaries()
	return set.broken != nil || len(set.list) > 0
}

// boundaryRefusesUnattended is the rule for loops and jobs in a boundary, "" when sp is neither.
// Today the rule is that there are none: every engine a loop or a job starts is chosen by the
// loop's or the job's own configuration, not by the boundary. The change that makes loops work
// in a boundary replaces this function and nothing else.
func boundaryRefusesUnattended(b *boundary, sp *Spec, dir string) string {
	switch sp.Run {
	case "loop":
		return "loops are not available in a boundary yet, and " + dir + " is in the boundary " + b.Path
	case "job":
		return "jobs are not available in a boundary yet, and " + dir + " is in the boundary " + b.Path
	}
	return ""
}

// listed is "only the engine opencode", "only the engines claude, codex", or "no engine".
func listed(the string, names []string) string {
	switch len(names) {
	case 0:
		return "no " + strings.TrimPrefix(the, "the ")
	case 1:
		return "only " + the + " " + names[0]
	}
	return "only " + the + "s " + strings.Join(names, ", ")
}

// Keep legacy list refusals verbatim while describing an unrestricted policy.
func modelPolicyText(b *boundary) string {
	if b.ModelsMode == policyAny {
		return policyText(b.ModelsMode, b.Models, "model")
	}
	return listed("the model", b.Models)
}
