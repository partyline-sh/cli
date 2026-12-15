package main

import (
	"slices"
	"strings"
)

// Putting a claude or codex command back on one conversation, for a restart from the ctrl-\
// menu's boundary screens. The conversation is the recorded native id and nothing else: a
// command that resumes another one (codex resume --last, another id) is not reused, and a prompt
// given on the command line is dropped, never sent again. A word partyline cannot tell from a
// prompt (a flag it does not know, followed by a plain word) stops the rewrite: the session is
// left running and the confirmation says why. The flag lists were read from each CLI's --help.

// argvFlags is how an engine's flags take values.
type argvFlags struct {
	value    []string // take the next word
	many     []string // take every plain word up to the next flag
	switches []string // take none
	optional []string // take the next word when it is a plain word
	maybe    []string // take the next word or none: a plain word after one is ambiguous
}

var claudeArgvFlags = argvFlags{
	value: []string{"--model", "--fallback-model", "--permission-mode", "--settings", "--setting-sources", "--append-system-prompt",
		"--system-prompt", "--output-format", "--input-format", "--agent", "--agents", "--max-turns", "--max-budget-usd",
		"--json-schema", "--permission-prompt-tool", "--session-id"},
	many: []string{"--add-dir", "--mcp-config", "--allowedTools", "--allowed-tools", "--disallowedTools", "--disallowed-tools",
		"--tools", "--betas", "--plugin-dir", "--file"},
	switches: []string{"--dangerously-skip-permissions", "--allow-dangerously-skip-permissions", "--verbose", "--print", "-p",
		"--ide", "--strict-mcp-config", "--include-partial-messages", "--replay-user-messages", "--chrome", "--no-chrome",
		"--disable-slash-commands", "--mcp-debug", "--continue", "-c", "--fork-session"},
	optional: []string{"--resume", "-r"}, // an id, or none to pick one
	maybe:    []string{"--debug", "-d", "--worktree", "-w", "--from-pr"},
}

var codexArgvFlags = argvFlags{
	value: []string{"-m", "--model", "-c", "--config", "-p", "--profile", "-s", "--sandbox", "-a", "--ask-for-approval",
		"-C", "--cd", "--add-dir", "--local-provider", "--enable", "--disable"},
	many:     []string{"-i", "--image"},
	switches: []string{"--oss", "--full-auto", "--dangerously-bypass-approvals-and-sandbox", "--yolo", "--search", "--last", "--all"},
}

// argvWords splits argv[1:] into the flags (with their values) and the plain words that belong to
// no flag, in order. Everything after "--" is a plain word. why is set when a plain word cannot be
// told from a flag's value.
func argvWords(argv []string, f argvFlags) (flags [][]string, plain []string, why string) {
	many := false
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		next := ""
		if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "-") {
			next = argv[i+1]
		}
		switch {
		case a == "--":
			return flags, append(plain, argv[i+1:]...), ""
		case !strings.HasPrefix(a, "-") || a == "-":
			if many {
				flags[len(flags)-1] = append(flags[len(flags)-1], a)
			} else {
				plain = append(plain, a)
			}
			continue
		}
		many = false
		name, _, eq := strings.Cut(a, "=")
		switch {
		case eq || slices.Contains(f.switches, name):
			flags = append(flags, []string{a})
		case slices.Contains(f.value, name):
			flags = append(flags, []string{a})
			if i+1 < len(argv) {
				flags[len(flags)-1], i = append(flags[len(flags)-1], argv[i+1]), i+1
			}
		case slices.Contains(f.optional, name):
			flags = append(flags, []string{a})
			if next != "" {
				flags[len(flags)-1], i = append(flags[len(flags)-1], next), i+1
			}
		case slices.Contains(f.many, name):
			flags, many = append(flags, []string{a}), true
		case next != "" && slices.Contains(f.maybe, name):
			return nil, nil, "its command has " + a + " " + next + ", and partyline cannot tell whether " + next + " is that flag's value or a prompt"
		case next != "":
			return nil, nil, "its command has " + a + ", a flag partyline does not know, followed by " + next + ", which it cannot tell from a prompt"
		default:
			flags = append(flags, []string{a})
		}
	}
	return flags, plain, ""
}

// claudeResumeArgv is argv on the conversation id: any --resume, --continue, --session-id and
// --fork-session dropped, a prompt dropped, and --resume <id> added.
func claudeResumeArgv(argv []string, id string) ([]string, string) {
	flags, _, why := argvWords(argv, claudeArgvFlags)
	if why != "" {
		return nil, why
	}
	out := []string{argv[0]}
	for _, fl := range flags {
		name, _, _ := strings.Cut(fl[0], "=")
		if !slices.Contains([]string{"--resume", "-r", "--session-id", "--continue", "-c", "--fork-session"}, name) {
			out = append(out, fl...)
		}
	}
	return append(out, "--resume", id), ""
}

// codexResumeArgv is argv as `codex resume <id>` with its flags, a prompt dropped. A command that
// already resumes is kept only when it resumes this id.
func codexResumeArgv(argv []string, id string) ([]string, string) {
	flags, plain, why := argvWords(argv, codexArgvFlags)
	if why != "" {
		return nil, why
	}
	if len(plain) > 0 && plain[0] == "resume" {
		switch {
		case slices.ContainsFunc(flags, func(fl []string) bool { return fl[0] == "--last" || fl[0] == "--all" }):
			return nil, "its command resumes the last conversation, which may not be this one (cannot resume this conversation)"
		case len(plain) < 2:
			return nil, "its command resumes a conversation chosen when it started (cannot resume this conversation)"
		case plain[1] != id:
			return nil, "its command resumes another conversation, " + plain[1] + " (cannot resume this conversation)"
		}
	}
	out := []string{argv[0], "resume", id}
	for _, fl := range flags {
		out = append(out, fl...)
	}
	return out, ""
}
