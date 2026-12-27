package main

import "strings"

// tmuxLiteralArgs makes every word of one tmux command reach tmux as that word.
//
// tmux reads an argument that ENDS in `;` as the end of the command, and the arguments after it as
// the next command: a pane command whose last word was `x;` followed by `kill-server` would run
// both. A backslash before the final `;` is tmux's own escape for a literal one, and tmux removes
// it. Use it for a command built from data (a session's argv, label, folder); a caller that means
// to chain commands passes a lone ";" and does not go through here.
func tmuxLiteralArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if strings.HasSuffix(a, ";") {
			a = a[:len(a)-1] + `\;`
		}
		out[i] = a
	}
	return out
}

// tmuxDir is a folder as the value of `-c`. tmux expands formats there, so a folder named
// `dir#{session_name}x` started its pane somewhere else; `##` is tmux's literal `#`.
func tmuxDir(dir string) string { return strings.ReplaceAll(dir, "#", "##") }

// tmuxTypeKeys is the send-keys command that types line into pane as literal keys, whatever it
// starts or ends with. "--" ends the options, so a line that starts with "-" is keys. A line
// that ends in ";" is typed in pieces: tmux reads a last word ending in ";" as the end of the
// command, and its own escape for that (a backslash before the ";") eats a backslash the line
// itself ends in ("x\;" was typed as "x;"). So the semicolons at the end are each given as the
// word `\;`, which tmux types as ";", after the rest of the line.
func tmuxTypeKeys(pane, line string) []string {
	args := []string{"send-keys", "-t", pane, "-l", "--"}
	body := strings.TrimRight(line, ";")
	if body != "" {
		args = append(args, body)
	}
	for range len(line) - len(body) {
		args = append(args, `\;`)
	}
	return args
}
