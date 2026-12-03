package surfacegen

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

// The man page is prose written by hand, except for one region: the command reference, which is
// generated from the same declarations `ptln <command> --help` prints. That region is what drifted
// in the 2026-12 audit (wrong `wt prune` and `llms prune` descriptions, missing subcommands), and
// generating it means the man page and the CLI cannot disagree about what a command takes.

const manPagePath = "docs/partyline.1"

const (
	manBegin = `.\" BEGIN GENERATED COMMAND REFERENCE — GENERATED — DO NOT EDIT this region; it comes from internal/clispec (make surface-gen).`
	manEnd   = `.\" END GENERATED COMMAND REFERENCE`
)

// genManPage returns the man page with its generated region rewritten. A page without the
// markers is an error: silently skipping it would make the check pass on a page that was never
// generated.
func genManPage(root string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manPagePath)))
	if err != nil {
		return nil, err
	}
	i := bytes.Index(b, []byte(manBegin))
	j := bytes.Index(b, []byte(manEnd))
	if i < 0 || j < i {
		return nil, fmt.Errorf("%s: missing the generated command reference markers", manPagePath)
	}
	var out bytes.Buffer
	out.Write(b[:i])
	out.WriteString(manBegin + "\n")
	out.Write(genManCommands())
	out.Write(b[j:])
	return out.Bytes(), nil
}

func genManCommands() []byte {
	var b bytes.Buffer
	b.WriteString(".SH COMMAND REFERENCE\n")
	b.WriteString("Every command, its usage, subcommands and flags, from the same declarations that\n")
	b.WriteString("print each command's \\fB\\-\\-help\\fR.\n")
	for _, c := range clispec.Commands {
		if c.Hidden {
			continue
		}
		fmt.Fprintf(&b, ".SS %s\n", roff("ptln "+c.Name))
		b.WriteString(roffLine(c.Summary) + "\n")
		if len(c.Aliases) > 0 {
			b.WriteString(roffLine("Also: "+strings.Join(c.Aliases, ", ")) + "\n")
		}
		usage := c.Usage
		if len(usage) == 0 {
			usage = []string{"ptln " + c.Name}
		}
		b.WriteString(".PP\n.nf\n")
		for _, u := range usage {
			b.WriteString(roffLine(u) + "\n")
		}
		b.WriteString(".fi\n")
		for _, s := range c.Subs {
			name, doc, _ := strings.Cut(s, ":")
			fmt.Fprintf(&b, ".TP\n.B %s\n%s\n", roff(strings.TrimSpace(name)), roffLine(strings.TrimSpace(doc)))
		}
		for _, f := range c.Flags {
			left := "--" + f.Name
			if f.Arg != "" {
				left += " " + f.Arg
			}
			fmt.Fprintf(&b, ".TP\n.B %s\n%s\n", roff(left), roffLine(f.Doc))
		}
	}
	return b.Bytes()
}

// roff escapes text for use inside a roff line: backslashes, and hyphens so flags render as
// minus signs a reader can copy.
func roff(s string) string {
	s = strings.ReplaceAll(s, `\`, `\e`)
	return strings.ReplaceAll(s, "-", `\-`)
}

// roffLine is a whole text line: a leading "." or "'" would otherwise be read as a macro and the
// line dropped from the page (how docs/partyline.1:39 lost a sentence).
func roffLine(s string) string {
	s = roff(s)
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "'") {
		s = `\&` + s
	}
	return s
}
