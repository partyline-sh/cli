package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// `ptln ps stop <session|pid|container>` and `ptln ps stop --left`: what will stop is listed and
// asked for (y/N) unless --yes. A session or --left takes everything but folder and compose
// matches; a pid or container takes that one, from a list or from "started before tracking",
// because it was named. Never from a pane the phone can use.

func psStopRun(args []string, in io.Reader, out io.Writer) error {
	if remoteCommandInPhonePane() {
		return errors.New("ptln ps stop refused: this command is running inside a pane the phone can use, and nothing is stopped from there; run it from a pane that is not included (ptln ps lists what is running)")
	}
	yes, left, target := false, false, ""
	for _, a := range args {
		switch {
		case a == "--yes" || a == "-y":
			yes = true
		case a == "--left":
			left = true
		case strings.HasPrefix(a, "-") || target != "":
			return errors.New(psUsage)
		default:
			target = a
		}
	}
	if left == (target != "") {
		return errors.New(psUsage)
	}
	st, err := procScanNow(psNow())
	if err != nil {
		return err
	}
	chosen, note, err := psStopTargets(st, target, left)
	if err != nil {
		return err
	}
	if note != "" {
		fmt.Fprintln(out, note)
	}
	if len(chosen) == 0 {
		fmt.Fprintln(out, "Nothing to stop.")
		return nil
	}
	if !yes {
		fmt.Fprintf(out, "This stops %d:\n", len(chosen))
		for _, e := range chosen {
			fmt.Fprintln(out, "  "+psChosenLine(e))
		}
		fmt.Fprint(out, "Stop them? [y/N] ")
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(out, "Nothing stopped.")
			return nil
		}
	}
	results := procStop(chosen)
	for _, r := range results {
		fmt.Fprintln(out, procStopLine(r))
	}
	fmt.Fprintln(out, procFreed(results))
	_, _ = procScanNow(psNow()) // the lists without what stopped
	return nil
}

func psChosenLine(e procEntry) string {
	if e.isContainer() {
		return "⧉ " + e.Name + " " + e.Image + " " + shortID(e.Container)
	}
	line := strconv.Itoa(e.PID) + " " + oneRow(chatSafe(e.Command))
	if e.Match == procByFolder || e.Match == procByCompose {
		line += " (" + e.Match + ")"
	}
	return line
}

// psStopTargets resolves what to stop: --left, a session's name or id, a pid, or a container's ID
// (or its start) or name.
func psStopTargets(st procState, target string, left bool) (chosen []procEntry, note string, err error) {
	matched := 0
	if left {
		for _, s := range procLeft(st) {
			stop, m := procStoppable(s.Entries)
			chosen, matched = append(chosen, stop...), matched+m
		}
		return chosen, psMatchedNote(matched), nil
	}
	for _, s := range st.Sessions {
		if strings.EqualFold(s.Name, target) || s.ID == target {
			stop, m := procStoppable(s.Entries)
			chosen, matched = append(chosen, stop...), matched+m
		}
	}
	if chosen != nil || matched > 0 {
		return chosen, psMatchedNote(matched), nil
	}
	all := append([]procEntry(nil), st.Before...)
	for _, s := range st.Sessions {
		all = append(all, s.Entries...)
	}
	if pid, perr := strconv.Atoi(target); perr == nil {
		for _, e := range all {
			if !e.isContainer() && e.PID == pid {
				return []procEntry{e}, "", nil
			}
		}
		return nil, "", fmt.Errorf("pid %d is on no session's list and was not started before tracking: ptln ps stop only stops what ptln ps --left lists", pid)
	}
	for _, e := range all {
		if e.isContainer() && (e.Name == target || len(target) >= 4 && strings.HasPrefix(e.Container, target)) {
			return []procEntry{e}, "", nil
		}
	}
	return nil, "", fmt.Errorf("%q names no session, pid or container that ptln ps lists", target)
}

func psMatchedNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d matched by folder or compose %s not stopped unless named: ptln ps stop <pid|container>", n, plural(n, "is", "are"))
}
