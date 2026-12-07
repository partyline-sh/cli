package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// session_model.go: the model of an INTERACTIVE session, for every engine, in one place.
//
// Spec.Args builds a headless turn (`claude -p`, `codex exec`); a session a person sits in takes
// the same model through a flag of the interactive command, and that flag is Spec.ModelFlags. The
// model is something partyline sets and can read back off an argv, never a pass-through: after
// WithSessionModel an argv carries exactly one model flag, the one that was asked for, and an
// argv partyline cannot be sure of is refused, not guessed at (session_model_scan.go).

// ForProgram finds an engine by its name or by the program it runs as ("agy" is antigravity).
func ForProgram(program string) (Spec, bool) {
	name := strings.ToLower(filepath.Base(program))
	if s, ok := specs[name]; ok {
		return s, true
	}
	for _, s := range specs {
		if s.Bin == name {
			return s, true
		}
	}
	return Spec{}, false
}

// ModelIDMax is the longest model id accepted.
const ModelIDMax = 200

// modelID is the whole rule for a model id: ASCII letters and digits and . _ : / @ + = - [ ] only,
// starting with a letter or digit. The brackets are for ids such as "sonnet[1m]"; an argv word is
// handed to the engine as it is, with no shell between, so they need no quoting. An allow-list, because the id is placed on a command line that
// tmux, a shell wrapper and the engine all read: `;` ends a tmux command, and a zero-width or
// bidirectional character makes two different ids look the same on screen.
var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+=\[\]-]{0,199}$`)

// IsModelID reports whether id could be a model id. It says nothing about whether any engine
// serves a model of that name.
func IsModelID(id string) bool { return modelID.MatchString(id) }

// ValidateModel refuses an id that is not a model id, naming the first character that is wrong.
func ValidateModel(id string) error {
	if id == "" {
		return errors.New("--model needs a model id, and it was empty")
	}
	if IsModelID(id) {
		return nil
	}
	const allowed = "a model id is ASCII letters, digits and . _ : / @ + = - [ ] only, starting with a letter or digit"
	for i, n := 0, 1; i < len(id); n++ {
		r, size := utf8.DecodeRuneInString(id[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			return fmt.Errorf("--model %q is not a model id: byte %d is not valid UTF-8; %s", id, i+1, allowed)
		case !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", r) && (n == 1 || !strings.ContainsRune("._:/@+=-[]", r)):
			return fmt.Errorf("--model %q is not a model id: character %d is %q (U+%04X); %s", id, n, r, r, allowed)
		}
		i += size
	}
	return fmt.Errorf("--model is not a model id: it is %d characters long and the limit is %d", len(id), ModelIDMax)
}

// WithSessionModel returns argv starting (or resuming) the engine's interactive session on model.
// A model flag already in argv is removed first, so the result names exactly one model and
// applying it twice changes nothing. The flag goes before the first option, which is after the
// program for `claude --resume <id>` and after the subcommand and its id for `codex resume <id>`.
// argv itself is not modified.
//
// It refuses, instead of guessing, when argv sets a model in a way partyline cannot manage
// (UnmanagedModel): leaving that in place would start the engine on a model nobody recorded.
func WithSessionModel(program string, argv []string, model string) ([]string, error) {
	return WithSessionModelIn("", program, argv, model)
}

// WithSessionModelIn is WithSessionModel for a session whose folder is dir: a flag that names a
// file by a relative path (claude --settings) is read from there, not from ptln's own folder.
func WithSessionModelIn(dir, program string, argv []string, model string) ([]string, error) {
	if err := ValidateModel(model); err != nil {
		return nil, err
	}
	spec, ok := ForProgram(program)
	if !ok {
		return nil, fmt.Errorf("--model: %q is not an engine partyline knows", program)
	}
	if len(spec.ModelFlags) == 0 {
		return nil, fmt.Errorf("--model is not available for %s: partyline has no confirmed model flag for its interactive session, so choose the model inside %s", spec.Name, spec.Name)
	}
	if len(argv) == 0 {
		argv = []string{spec.Bin}
	}
	if spec.Name == "opencode" {
		if err := opencodeModelFlagRefusal(argv, model); err != nil {
			return nil, err
		}
	}
	found, doubt := scanModelFlags(spec, dir, argv[1:])
	if doubt != "" {
		return nil, fmt.Errorf("--model %s cannot be set for %s: its command already sets a model in a way partyline cannot manage (%s)", model, spec.Name, doubt)
	}
	rest := make([]string, 0, len(argv))
	for i, a := range argv[1:] {
		if !found.covers(i) {
			rest = append(rest, a)
		}
	}
	at := len(rest)
	for i, a := range rest {
		if strings.HasPrefix(a, "-") { // the first option, or the `--` that ends them
			at = i
			break
		}
	}
	out := make([]string, 0, len(rest)+3)
	out = append(out, argv[0])
	out = append(out, rest[:at]...)
	out = append(out, spec.ModelFlags[0], model)
	return append(out, rest[at:]...), nil
}

// ArgvModel is the model argv's own flags name: ok when argv carries the engine's model flag, in
// a form partyline manages, naming one model, and nothing else in it could set another.
func ArgvModel(program string, argv []string) (model string, ok bool) {
	return ArgvModelIn("", program, argv)
}

// ArgvModelIn is ArgvModel for a session whose folder is dir.
func ArgvModelIn(dir, program string, argv []string) (model string, ok bool) {
	spec, known := ForProgram(program)
	if !known || len(argv) < 2 {
		return "", false
	}
	found, doubt := scanModelFlags(spec, dir, argv[1:])
	if doubt != "" || len(found) == 0 {
		return "", false
	}
	for _, f := range found[1:] {
		if f.value != found[0].value {
			return "", false // two different models: which one wins is the engine's business
		}
	}
	return found[0].value, true
}

// ModelUnknown is how UnmanagedModel's answer begins when it cannot tell: the program is not an
// engine partyline knows, or nobody has listed the ways that engine can be given a model. It is a
// different answer from "" (looked, found none); a caller that must know the model refuses both.
const ModelUnknown = "unknown"

// UnmanagedModel reports that argv sets, or may set, a model in a way partyline did not choose
// and cannot read back: a config override, a profile, an agent, a flag in a position where it may
// be another flag's value, two model flags that disagree. "" means it looked and found none.
func UnmanagedModel(program string, argv []string) string {
	return UnmanagedModelIn("", program, argv)
}

// UnmanagedModelIn is UnmanagedModel for a session whose folder is dir.
func UnmanagedModelIn(dir, program string, argv []string) string {
	spec, known := ForProgram(program)
	if !known {
		return ModelUnknown + ": " + filepath.Base(program) + " is not an engine partyline knows"
	}
	if spec.ModelElsewhere == nil {
		return ModelUnknown + ": partyline has no list of the ways " + spec.Name + " can be given a model"
	}
	if len(argv) < 2 {
		return ""
	}
	found, doubt := scanModelFlags(spec, dir, argv[1:])
	if doubt != "" {
		return doubt
	}
	for _, f := range found {
		if f.value != found[0].value {
			return fmt.Sprintf("two model flags that disagree: %s and %s", found[0].value, f.value)
		}
	}
	return ""
}
