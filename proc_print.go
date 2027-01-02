package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

// How `ptln ps` prints: SESSION, PID, COMMAND, PORT, UP, MEM, the session named on its first row.
// A detached process is marked "det", a folder match "folder".

const psBeforeShown = 10 // "started before tracking" rows without --all

// psCommandWidth is how much of a command line a row shows.
const psCommandWidth = 44

type psRow [6]string

func psEntryRow(session string, e procEntry, now time.Time) psRow {
	pid, command := strconv.Itoa(e.PID), e.Command
	started := e.Start
	if e.isContainer() {
		pid, command, started = "⧉", e.Name+" "+e.Image, e.Created
	}
	command = runewidth.Truncate(oneRow(chatSafe(command)), psCommandWidth, "…")
	switch {
	case e.Match == procByFolder:
		command += " · folder"
	case e.Match == procByCompose:
		command += " · compose"
	case e.Detached:
		command += " · det"
	}
	if len(e.Probably) > 0 {
		command += " · probably " + strings.Join(e.Probably, " or ")
	}
	up := ""
	if at, err := time.Parse(time.RFC3339, started); err == nil {
		up = tabAge(now.Sub(at))
	}
	mem := ""
	if !e.isContainer() {
		mem = strconv.Itoa(e.MemMB) + " MB"
	}
	return psRow{session, pid, command, psPorts(e.Ports), up, mem}
}

func psPorts(ports []int) string {
	var out []string
	for _, p := range ports {
		out = append(out, ":"+strconv.Itoa(p))
	}
	return strings.Join(out, " ")
}

// psTable prints rows under the header, each column as wide as its widest cell; without the
// SESSION column when no row names one.
func psTable(out io.Writer, rows []psRow) {
	head := psRow{"SESSION", "PID", "COMMAND", "PORT", "UP", "MEM"}
	all := append([]psRow{head}, rows...)
	from := 1
	var w [6]int
	for _, r := range all {
		for i, c := range r {
			w[i] = max(w[i], runewidth.StringWidth(c))
		}
		if r[0] != "" && r != head {
			from = 0
		}
	}
	for _, r := range all {
		var b strings.Builder
		for i, c := range r {
			if i < from {
				continue
			}
			if i == 5 || i == 1 { // numbers right-aligned
				b.WriteString(strings.Repeat(" ", w[i]-runewidth.StringWidth(c)) + c)
			} else {
				b.WriteString(runewidth.FillRight(c, w[i]))
			}
			if i < 5 {
				b.WriteString("  ")
			}
		}
		fmt.Fprintln(out, strings.TrimRight(b.String(), " "))
	}
}

// procTotals is what a list holds: processes, their memory, containers.
func procTotals(entries []procEntry) (procs, mb, containers int) {
	for _, e := range entries {
		if e.isContainer() {
			containers++
		} else {
			procs++
			mb += e.MemMB
		}
	}
	return
}

func psSessionRows(sessions []*procSession, label func(*procSession) string, now time.Time) (rows []psRow, all []procEntry) {
	for _, s := range sessions {
		for i, e := range s.Entries {
			name := ""
			if i == 0 {
				name = label(s)
			}
			rows = append(rows, psEntryRow(name, e, now))
			all = append(all, e)
		}
	}
	return rows, all
}

func psSummary(procs, mb, containers, sessions int) string {
	text := fmt.Sprintf("%d %s", procs, plural(procs, "process", "processes"))
	if containers > 0 {
		text += fmt.Sprintf(" and %d %s", containers, plural(containers, "container", "containers"))
	}
	return text + fmt.Sprintf(" for %d %s · %d MB", sessions, plural(sessions, "session", "sessions"), mb)
}

func psPrintOpen(out io.Writer, open []*procSession, now time.Time) {
	if len(open) == 0 {
		fmt.Fprintln(out, "Nothing running that a session started.")
		return
	}
	rows, all := psSessionRows(open, func(s *procSession) string { return s.Name }, now)
	procs, mb, containers := procTotals(all)
	fmt.Fprintln(out, psSummary(procs, mb, containers, len(open)))
	fmt.Fprintln(out)
	psTable(out, rows)
}

func psPrintLeft(out io.Writer, closed []*procSession, before []procEntry, all bool, now time.Time) {
	if len(closed) == 0 {
		fmt.Fprintln(out, "Nothing left running by closed sessions.")
	} else {
		rows, entries := psSessionRows(closed, func(s *procSession) string { return s.Name + " · closed " + tabAge(now.Sub(s.Closed)) + " ago" }, now)
		procs, mb, containers := procTotals(entries)
		fmt.Fprintln(out, "Left running: "+psSummary(procs, mb, containers, len(closed)))
		fmt.Fprintln(out)
		psTable(out, rows)
	}
	fmt.Fprintln(out)
	if len(before) == 0 {
		fmt.Fprintln(out, "Nothing started before tracking.")
		return
	}
	shown := before
	if !all && len(shown) > psBeforeShown {
		shown = shown[:psBeforeShown]
	}
	fmt.Fprintf(out, "Started before tracking: %d (nothing here stops unless you name it)\n\n", len(before))
	var rows []psRow
	for _, e := range shown {
		rows = append(rows, psEntryRow("", e, now))
	}
	psTable(out, rows)
	if n := len(before) - len(shown); n > 0 {
		fmt.Fprintf(out, "… and %d more: ptln ps --left --all\n", n)
	}
}
