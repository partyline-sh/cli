package engine

import (
	"fmt"
	"strings"
	"unicode"
)

// first_prompt.go: handing a new interactive session its first message on its command line.
//
// Measured on opencode 2.4.4 against a local stand-in for a model server
// (docs/plans/data-boundaries-measurements.md, "opencode 2.4.4: --prompt"): `opencode
// --prompt=<text>` opens the interactive screen with <text> already sent as the first message.
// As ONE argument it arrives exactly as given: quotes, backticks, $( ) and 2000 characters. The
// two-argument form `--prompt <text>` does not: a text that starts with "-" is read as opencode's
// own flags (`--prompt --version` prints the version and exits), so only the = form is written.
//
// No other engine has a measured flag. gemini (0.45.2) and antigravity (agy 1.4.0) list
// --prompt-interactive in their help; neither was observed taking a message, so neither is used.
// goose (1.43.0) lists nothing of the kind under `goose session`.

// FirstPromptMax is the longest first message written on a command line, in characters.
const FirstPromptMax = 2000

// FirstPromptRefusal says why engine cannot be handed a first message at its start, or "" for
// one that can. It asks no program, so a screen can call it while drawing; FirstPromptArg checks
// the installed version when a session is started.
func FirstPromptRefusal(engine string) string {
	switch engine {
	case "opencode":
		return ""
	case "gemini", "antigravity":
		return fmt.Sprintf("%s's help lists --prompt-interactive for a first message, and partyline has not seen it take one, so it does not use it", engine)
	case "goose":
		return "goose has no option that takes a first message for an interactive session"
	}
	return fmt.Sprintf("partyline knows no way to hand %s a first message", engine)
}

// FirstPromptArg is the one argument that hands engine text as the first message of a new
// interactive session. The text is one line with no control characters, at most FirstPromptMax
// characters; anything else is refused, never altered.
func FirstPromptArg(engine, text string) (string, error) {
	if why := FirstPromptRefusal(engine); why != "" {
		return "", fmt.Errorf("%s", why)
	}
	if major := OpencodeMajor(); major != 2 {
		return "", fmt.Errorf("a first message is handed to opencode with --prompt, which was measured on opencode 2 only, and the installed opencode's version reads as %d", major)
	}
	switch n := len([]rune(text)); {
	case strings.TrimSpace(text) == "":
		return "", fmt.Errorf("the first message is empty")
	case n > FirstPromptMax:
		return "", fmt.Errorf("the first message is %d characters long and the limit is %d", n, FirstPromptMax)
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", fmt.Errorf("the first message holds a control character or a line break; it is one line of text")
	}
	return "--prompt=" + text, nil
}
