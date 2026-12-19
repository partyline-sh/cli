package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// `ptln boundary show <name>`: one boundary with its status, its rules and folders, the sessions
// in it and the sessions elsewhere that still need a restart to be kept from it.

func boundaryShow(acts *boundaryActs, f manageFlags, out io.Writer) error {
	sum := acts.summary()
	if sum.Problem != "" {
		return fmt.Errorf("%s", sum.Problem)
	}
	b, g, err := sum.find(f.args[0])
	if err != nil {
		return err
	}
	if f.asJSON {
		return printJSON(out, b)
	}
	def := b.DefaultModel
	if def == "" {
		def = defaultModelLabel(b.ModelsMode)
	}
	folders := "none yet: add one with `ptln boundary add <dir> --to " + quoteArg(b.Name) + "`"
	if len(b.Folders) > 0 {
		var paths []string
		for _, p := range b.Folders {
			paths = append(paths, tildeHome(p))
		}
		folders = strings.Join(paths, ", ")
	}
	fmt.Fprintf(out, "%s  %s\n  allowed        %s · %s\n  starts on      %s\n  folders        %s\n", b.Name, statusLine(b), policyText(b.EnginesMode, b.Engines, "engine"), policyText(b.ModelsMode, b.Models, "model"), def, folders)
	fmt.Fprintf(out, "  mcp servers    %s\n", g.rules(boundaryFolder{}).describeMCP())
	if fix := boundaryFixCommand(g); fix != "" {
		fmt.Fprintf(out, "Repair empty rule: %s\n", fix)
	}
	for _, name := range sortedMapKeys(b.UnavailableEngines) {
		fmt.Fprintf(out, "  unavailable    %s: %s\n", name, b.UnavailableEngines[name])
	}
	for _, p := range b.Missing {
		fmt.Fprintf(out, "  missing        %s is no longer there\n", p)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if len(b.Sessions) == 0 {
		fmt.Fprintln(out, "Sessions here: none.")
	} else {
		fmt.Fprintln(out, "Sessions here:")
		for _, s := range b.Sessions {
			rules := s.Rules
			if s.Outside {
				rules = menuOutsideBoundary
			}
			fmt.Fprintf(tw, "  tab %s\t%s\t%s\t%s\t%s\t%s\n", s.Tab, s.Title, s.Engine, orDash(s.Model), sessionStateWord(s.State), rules)
		}
		tw.Flush()
	}
	if len(b.Elsewhere) > 0 {
		fmt.Fprintln(out, "Need a restart to be kept from this boundary:")
		for _, s := range b.Elsewhere {
			fmt.Fprintf(tw, "  tab %s\t%s\t%s\t%s\n", s.Tab, s.Title, s.Engine, sessionStateWord(s.State))
		}
		tw.Flush()
	}
	if b.Unknown > 0 {
		fmt.Fprintf(out, "%d more need a restart, but which boundary they can read could not be worked out (`ptln boundary check` in their folder says why).\n", b.Unknown)
	}
	if b.ToRestart > 0 {
		fmt.Fprintf(out, "`ptln boundary restart %s` restarts them, after showing what it does.\n", quoteArg(b.Name))
	}
	return nil
}

// statusLine is a boundary's status with why, as ls and show print it.
func statusLine(b boundaryInfo) string {
	switch {
	case b.Status == boundaryRestart:
		return fmt.Sprintf("needs restart (%d): %s", b.ToRestart, b.Why)
	case b.Status == boundaryUnknown:
		return fmt.Sprintf("unknown (restart to check, %d): %s", b.ToRestart, b.Why)
	case b.Why != "":
		return b.Status + ": " + b.Why
	}
	return b.Status
}

// sessionStateWord is a session's state as a list says it.
func sessionStateWord(state string) string {
	switch state {
	case "waiting":
		return "needs you"
	case "active":
		return "working"
	case "":
		return "-"
	}
	return state
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func printJSON(out io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}
