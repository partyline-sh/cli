package engine

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// opencode 2 and the model of an interactive session.
//
// Measured on opencode 2.4.4 (docs/plans/data-boundaries-measurements.md): the interactive command
// takes no -m/--model and no --agent, and prints its help and exits when given one. It starts on
// the "model" its project's opencode.json names, else on the person's most recent model. Only
// `opencode run`, the headless command, still takes -m. opencode 1 took -m on both.
//
// So for an interactive opencode session partyline writes a model flag only on opencode 1. When
// the installed version cannot be read it is treated as opencode 2: a refusal the person can act
// on, where the other guess is a session that exits at once.

var opencodeVersion = regexp.MustCompile(`(?m)^\s*(?:opencode\s+)?v?(\d+)\.\d+`)

var opencodeMajorOnce = sync.OnceValue(func() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "opencode", "--version").Output()
	if err != nil {
		return 0
	}
	return parseOpencodeMajor(string(out))
})

func parseOpencodeMajor(out string) int {
	m := opencodeVersion.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// OpencodeMajor is the installed opencode's major version, asked of `opencode --version` once in
// this process; 0 when it cannot be read. A variable so a test can stand in for the program.
var OpencodeMajor = func() int { return opencodeMajorOnce() }

// OpencodeHeadless: argv is `opencode run …`, the command that takes a model flag in every
// version. Anything else is the interactive command.
func OpencodeHeadless(argv []string) bool {
	for _, a := range argv[min(1, len(argv)):] {
		if a == "run" {
			return true
		}
		if len(a) == 0 || a[0] != '-' {
			return false
		}
	}
	return false
}

// OpencodeProjectModel is what the refusals say to do instead.
const OpencodeProjectModel = `opencode 2 takes the model of an interactive session from the "model" key of the project's opencode.json, which partyline does not write`

// OpencodeNoModelFlag is the refusal to write a model flag for an interactive opencode session.
// It is a type so a caller can give the advice that fits: the project's file, not --model.
type OpencodeNoModelFlag struct{ text string }

func (e *OpencodeNoModelFlag) Error() string { return e.text }

// opencodeModelFlagRefusal is why a model flag cannot be written for this opencode argv, or nil.
func opencodeModelFlagRefusal(argv []string, model string) error {
	if OpencodeHeadless(argv) {
		return nil
	}
	switch major := OpencodeMajor(); {
	case major == 1:
		return nil
	case major == 0:
		return &OpencodeNoModelFlag{fmt.Sprintf("--model %s cannot be set for opencode: its version could not be read (`opencode --version`), so it is treated as opencode 2, and %s", model, OpencodeProjectModel)}
	default:
		return &OpencodeNoModelFlag{fmt.Sprintf("--model %s cannot be set for opencode %d: its interactive command takes no model flag. %s", model, major, OpencodeProjectModel)}
	}
}

// OpencodeServerSubcommand is the subcommand of an opencode command that serves or attaches to
// a session instead of running one here (attach, serve, web), or "". What such a command reaches,
// or lets reach it, is not the session partyline starts.
func OpencodeServerSubcommand(argv []string) string {
	for _, a := range argv[min(1, len(argv)):] {
		if len(a) > 0 && a[0] == '-' {
			continue
		}
		if a == "attach" || a == "serve" || a == "web" {
			return a
		}
		return ""
	}
	return ""
}

// OpencodeResumes reads an interactive opencode command's --continue/-c (the most recent
// session) and --session/-s <id>, in every spelling. resumes is false when it has neither; id is
// "" for --continue. doubt: --session has no value.
func OpencodeResumes(argv []string) (resumes bool, id, doubt string) {
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			break
		}
		next := ""
		if i+1 < len(argv) {
			next = argv[i+1]
		}
		name, value := flagValue(a, next)
		if len(a) > 2 && a[:2] == "-s" && a[2] != '-' {
			name, value = "-s", strings.TrimPrefix(a[2:], "=")
		}
		switch name {
		case "--continue", "-c":
			resumes = true
		case "--session", "-s":
			if value == "" || strings.HasPrefix(value, "-") {
				return true, "", name + " has no value"
			}
			return true, value, ""
		}
	}
	return resumes, "", ""
}
