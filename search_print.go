package main

import (
	"fmt"
	"io"
	"strings"
)

// The text form of `ptln search`: a session a block, best match first.

// searchMarked is the excerpt with its matches set off: bold on a terminal, in brackets where
// there is no colour.
func searchMarked(h searchHit, color bool) string {
	open, shut := "[", "]"
	if color {
		open, shut = "\x1b[1m", "\x1b[22m"
	}
	var out strings.Builder
	at := 0
	for _, hl := range h.Highlights {
		if hl[0] < at || hl[1] > len(h.Excerpt) || hl[0] >= hl[1] {
			continue
		}
		out.WriteString(h.Excerpt[at:hl[0]] + open + h.Excerpt[hl[0]:hl[1]] + shut)
		at = hl[1]
	}
	out.WriteString(h.Excerpt[at:])
	return out.String()
}

func searchPrint(out io.Writer, rep searchReport, color bool) {
	faint := func(s string) string {
		if color {
			return cgDim + s + cgOff
		}
		return s
	}
	if rep.Query != "" {
		switch n := len(rep.Results); n {
		case 0:
			fmt.Fprintf(out, "No saved conversation matches %s.\n", termSafe(rep.Query))
		default:
			fmt.Fprintf(out, "%s for %s, best match first:\n", plural(n, "1 session", itoa(n)+" sessions"), termSafe(rep.Query))
		}
	}
	for _, h := range rep.Results {
		title := termSafe(h.Title)
		if title == "" {
			title = "untitled"
		}
		folder := tildeHome(h.Folder)
		if folder == "" {
			folder = "no folder recorded"
		}
		fmt.Fprintf(out, "\n%-8s %s  %s  %s\n", h.Engine, h.LastActive.Local().Format("2006-01-02"), termSafe(folder), title)
		fmt.Fprintf(out, "  %s\n", searchMarked(h, color))
		fmt.Fprintf(out, "  %s\n", faint(fmt.Sprintf("%s, %s · %s · ptln llms %s", h.Role, h.At.Local().Format("2006-01-02 15:04"),
			plural(h.Matches, "1 matching message", itoa(h.Matches)+" matching messages"), termSafe(h.Session))))
	}
	if rep.Query == "" {
		fmt.Fprintf(out, "Search index: %s of %s indexed (%s).\n", itoa(rep.Index.Indexed), plural(rep.Index.Sessions, "1 session", itoa(rep.Index.Sessions)+" sessions"), strings.Join(rep.Index.Engines, ", "))
	}
	if line := searchCoverageLine(rep.Index); line != "" {
		fmt.Fprintf(out, "\n%s\n", faint("Search index: "+line+"."))
	}
	if rep.Query == "" || len(rep.Results) == 0 {
		fmt.Fprintf(out, "%s\n", faint("Indexed engines: "+strings.Join(rep.Index.Engines, ", ")+". Not indexed: "+strings.Join(rep.Index.NotIndexed, ", ")+"."))
	}
}
