package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// An interactive opencode session in a boundary.
//
// Measured on opencode 2.4.4 (docs/plans/data-boundaries-measurements.md): the interactive
// command takes no model flag, ignores the configuration its environment names, and starts on
// the "model" of the opencode.json in the folder it is started in, else on the person's most
// recent model. So partyline passes no model. It reads that one file: a model there that the
// boundary allows lets the session start, with nothing added to its command; anything else is
// refused, and the refusal says what to put in the file. Partyline never writes it.
//
// Only opencode.json in the start folder was measured. `opencode --help` (2.4.4) documents no
// configuration locations, so the other project files opencode may read are not interpreted: when
// one of them is there, which file opencode follows is not known and the launch is refused.
//
// `opencode run` is not decided here: it takes -m in every version, as any headless run does.

// opencodeUnmeasuredConfigs are project files beside opencode.json whose precedence was not measured.
var opencodeUnmeasuredConfigs = []string{"opencode.jsonc", filepath.Join(".opencode", "opencode.json"), filepath.Join(".opencode", "opencode.jsonc")}

// boundaryOpencodeRule is the rule of b that refuses the interactive opencode session sp, which
// works in dir. decided is false when the general rule decides instead: a headless run, or a
// command that names its model itself.
func boundaryOpencodeRule(b *boundary, sp *Spec, dir string) (rule string, decided bool) {
	if sub := eng.OpencodeServerSubcommand(sp.Argv); sub != "" {
		return boundaryOpencodeResumeRule(b, sp.Argv, dir), true
	}
	if eng.OpencodeHeadless(sp.Argv) {
		return "", false
	}
	if _, named := eng.ArgvModelIn(sp.Dir, "opencode", sp.Argv); named {
		return "", false
	}
	start := sp.Dir
	if start == "" {
		start = dir
	}
	if given := eng.SessionDirs("opencode", sp.Argv, start); len(given) > 0 {
		start = given[len(given)-1] // "Directory to start OpenCode in"
	}
	file := filepath.Join(start, "opencode.json")
	put := `Put "model": "<an id the boundary allows>" in that file`
	if b.DefaultModel != "" {
		put = `Put "model": "` + b.DefaultModel + `" in that file`
	}
	put += " (partyline does not write it); the boundary " + b.Path + " allows " + listed("the model", b.Models)
	model, problem := opencodeProjectModel(start)
	switch {
	case problem != "":
		return "opencode starts on the model its project file names, and " + problem + ". " + put, true
	case !b.allowsModel(model):
		return "opencode starts on the model its project file names, and " + file + " names " + model + ", which matches none of the boundary's models. " + put, true
	}
	// The start is allowed. Every other model its configuration names must be too
	// (boundary_opencode_scan.go).
	if rule := opencodeConfigRule(b, start); rule != "" {
		return rule + ". The boundary " + b.Path + " allows " + listed("the model", b.Models), true
	}
	// A resumed session has a model of its own (boundary_opencode_resume.go).
	return boundaryOpencodeResumeRule(b, sp.Argv, start), true
}

// boundaryRefusesSharing is the rule for an engine's own session sharing, where partyline can see
// it asked for: opencode's --share, typed on the command of a session or of a run. What an
// engine's own configuration says about sharing is not read (`ptln boundary check` says so).
func boundaryRefusesSharing(b *boundary, engine string, argv []string) string {
	if engine != "opencode" {
		return ""
	}
	for _, a := range argv[min(1, len(argv)):] {
		if a == "--share" || strings.HasPrefix(a, "--share=") {
			return fmt.Sprintf("its command asks opencode to share the session (--share), and a session in the boundary %s is not shared", b.Path)
		}
	}
	return ""
}

// opencodeProjectModel is the model the opencode.json in dir names, or what stops it being read.
func opencodeProjectModel(dir string) (model, problem string) {
	file := filepath.Join(dir, "opencode.json")
	for _, other := range opencodeUnmeasuredConfigs {
		if _, err := os.Lstat(filepath.Join(dir, other)); err == nil {
			return "", filepath.Join(dir, other) + " is there too, and which of the two opencode follows was not measured (only " + file + " was)"
		}
	}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return "", "there is no " + file
	}
	if err != nil {
		return "", file + " cannot be read (" + err.Error() + ")"
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(data, &config); err != nil {
		return "", file + " cannot be read as JSON (" + err.Error() + ")"
	}
	if json.Unmarshal(config["model"], &model) != nil || !eng.IsModelID(model) {
		return "", file + " names no model"
	}
	return model, ""
}
