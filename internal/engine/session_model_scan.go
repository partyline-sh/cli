package engine

import (
	"fmt"
	"strings"
)

// Reading model flags off an argv without guessing.
//
// An argv is only words; whether `--model` is a flag or the value of the flag before it depends
// on that flag, and partyline does not carry every CLI's option table. So a model flag is read
// only where its position is certain, and everything else that could set a model is reported as
// doubt, never rewritten:
//
//   - nothing after `--` is an option;
//   - a model flag counts when the word before it is the program, a plain word (a subcommand, an
//     id, another flag's value), a `--flag=value`, or one of the engine's Switches;
//   - after any other flag it may be that flag's value, which is doubt;
//   - `-m` must be exactly `-m`: `-mono` after a flag that takes a value is a value;
//   - the engine's other ways to choose a model (Spec.ModelElsewhere) are doubt.

// modelFlagUse is one model flag found in option position: where, how many words, which model.
type modelFlagUse struct {
	at, words int
	value     string
}

type modelFlagUses []modelFlagUse

func (u modelFlagUses) covers(i int) bool {
	for _, f := range u {
		if i >= f.at && i < f.at+f.words {
			return true
		}
	}
	return false
}

// scanModelFlags finds the model flags in args (argv without the program) that can be managed,
// and describes the first thing that could set a model and cannot. doubt "" means found is all.
func scanModelFlags(spec Spec, dir string, args []string) (found modelFlagUses, doubt string) {
	note := func(format string, a ...any) {
		if doubt == "" {
			doubt = fmt.Sprintf(format, a...)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		next, hasNext := "", i+1 < len(args)
		if hasNext {
			next = args[i+1]
		}
		name, value, joined := splitModelFlag(a, spec.ModelFlags)
		if name == "" {
			if why := elsewhere(spec, dir, a, next); why != "" {
				note("%s", why)
			} else if gluedShortModel(a, spec.ModelFlags) {
				note("%s may be -m with its value attached", a)
			} else if groupedShortModel(a, spec.ModelFlags) {
				note("%s may be a group of short flags that includes the model flag", a)
			} else if name, ok := endpointAssignment(a); ok {
				note("%s is set on the command line, which can choose the model or where it is served from", name)
			}
			continue
		}
		words := 1
		if !joined {
			if !hasNext || next == "--" {
				note("%s has no value", a)
				continue
			}
			value, words = next, 2
		}
		switch {
		case i > 0 && mayTakeValue(spec, args[i-1]):
			note("%s follows %s, which may take it as its value", a, args[i-1])
		case !IsModelID(value):
			note("%s is followed by %q, which is not a model id", name, value)
		default:
			found = append(found, modelFlagUse{at: i, words: words, value: value})
			i += words - 1
		}
	}
	return found, doubt
}

// splitModelFlag recognises `--model`, `-m` and `--model=x` (joined). name "" is no model flag.
func splitModelFlag(arg string, flags []string) (name, value string, joined bool) {
	for _, f := range flags {
		if arg == f {
			return f, "", false
		}
		if v, ok := strings.CutPrefix(arg, f+"="); ok && strings.HasPrefix(f, "--") {
			return f, v, true
		}
	}
	return "", "", false
}

// gluedShortModel reports a word that would be `-m<value>` if it stood in option position.
func gluedShortModel(arg string, flags []string) bool {
	for _, f := range flags {
		if len(f) == 2 && len(arg) > 2 && strings.HasPrefix(arg, f) {
			return true
		}
	}
	return false
}

// groupedShortModel reports a word that may be several short flags written together, one of them
// the model flag: `-cm` is `-c -m` to a parser that groups them, and the word after it the model.
func groupedShortModel(arg string, flags []string) bool {
	if len(arg) < 3 || arg[0] != '-' || arg[1] == '-' || strings.Trim(arg[1:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return false
	}
	for _, f := range flags {
		if len(f) == 2 && strings.Contains(arg[1:], f[1:]) {
			return true
		}
	}
	return false
}

// endpointAssignment reports a word of the form NAME=value whose name is an environment variable
// that picks a model, a provider or an endpoint (ANTHROPIC_BASE_URL, OPENAI_API_BASE, ...).
func endpointAssignment(arg string) (name string, ok bool) {
	name, _, assigned := strings.Cut(arg, "=")
	if !assigned || name == "" || strings.Trim(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
		return "", false
	}
	for _, part := range []string{"BASE_URL", "API_BASE", "API_HOST", "ENDPOINT", "PROVIDER", "MODEL"} {
		if strings.Contains(name, part) {
			return name, true
		}
	}
	return name, strings.HasPrefix(name, "CLAUDE_CODE_USE_")
}

// mayTakeValue reports a flag that could consume the next word as its value: any flag that is
// not `--flag=value` and is not one of the engine's known switches.
func mayTakeValue(spec Spec, prev string) bool {
	if !strings.HasPrefix(prev, "-") || prev == "-" || strings.Contains(prev, "=") {
		return false
	}
	for _, s := range spec.Switches {
		if prev == s {
			return false
		}
	}
	return true
}
