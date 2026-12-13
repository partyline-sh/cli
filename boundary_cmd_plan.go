package main

import (
	"fmt"
	"io"
	"text/tabwriter"
)

// printPlan writes a plan the way the menu's confirmation lists it.
func printPlan(out io.Writer, head string, v boundaryPlanView) {
	fmt.Fprintln(out, head)
	if v.Refused != "" { // the refusal itself is the command's error, said once
		if v.Advice != "" {
			fmt.Fprintln(out, v.Advice)
		}
		return
	}
	if v.Folder != "" {
		fmt.Fprintf(out, "Its folder %s joins the boundary.\n", tildeHome(v.Folder))
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, where := range []string{"folder", "elsewhere"} {
		first := true
		for _, s := range v.Steps {
			if s.Where != where {
				continue
			}
			if first {
				tw.Flush()
				switch {
				case v.Kind == "close":
					fmt.Fprintln(out, "The session:")
				case where == "elsewhere":
					fmt.Fprintln(out, "Elsewhere, so they can no longer read its folders:")
				case v.Folder != "":
					fmt.Fprintln(out, "In this folder:")
				default:
					fmt.Fprintln(out, "In the boundary:")
				}
				first = false
			}
			working := ""
			if s.Working {
				working = "\t" + workingNow
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s%s\n", s.Action, s.Session.Ref, s.Session.Pane, s.Session.Title, s.Why, working)
		}
		tw.Flush()
	}
	fmt.Fprintf(out, "plan %s: `--yes --plan %s` does it only while it is still this plan. In scripts, name sessions by pane id (%%12).\n", v.ID, v.ID)
	if v.Folder != "" {
		fmt.Fprintln(out, "Off in this folder from now on: memory, chat, phone, loops, jobs. A session is not taken back out: to undo, `ptln boundary rm "+quoteArg(v.Folder)+"`.")
	}
}
