package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// `ptln ps`: the processes each session started, with their ports; `--left`: what closed sessions
// left running, then what was started before tracking. A run scans first (proc_watch.go), so it is
// as current as the machine.

const psUsage = "usage: ptln ps [--json] | ptln ps --left [--all] [--json] | ptln ps stop <session|pid|container> [--yes] | ptln ps stop --left [--yes]"

// psNow is the clock the listing reads ages against; a variable so goldens hold still.
var psNow = time.Now

func psMain(args []string) {
	if err := psRun(args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ptln ps:", err)
		os.Exit(1)
	}
}

func psRun(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "stop" {
		return psStopRun(args[1:], os.Stdin, out)
	}
	left, all, asJSON := false, false, false
	for _, a := range args {
		switch a {
		case "--left":
			left = true
		case "--all":
			all = true
		case "--json":
			asJSON = true
		default:
			return errors.New(psUsage)
		}
	}
	if all && !left {
		return errors.New("--all goes with --left")
	}
	now := psNow()
	st, err := procScanNow(now)
	if err != nil {
		return err
	}
	if left {
		closed := procLeft(st)
		if asJSON {
			return psJSON(out, map[string]any{"left": orEmptySessions(closed), "before": orEmptyEntries(st.Before)})
		}
		psPrintLeft(out, closed, st.Before, all, now)
		return nil
	}
	open := procOpen(st)
	if asJSON {
		return psJSON(out, map[string]any{"sessions": orEmptySessions(open)})
	}
	psPrintOpen(out, open, now)
	return nil
}

func psJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func orEmptySessions(s []*procSession) []*procSession {
	if s == nil {
		return []*procSession{}
	}
	return s
}

func orEmptyEntries(e []procEntry) []procEntry {
	if e == nil {
		return []procEntry{}
	}
	return e
}

// procOpen is the open sessions that have something running.
func procOpen(st procState) []*procSession {
	var out []*procSession
	for _, s := range st.Sessions {
		if s.open() && len(s.Entries) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// procLeft is the closed sessions that left something running.
func procLeft(st procState) []*procSession {
	var out []*procSession
	for _, s := range st.Sessions {
		if !s.open() && len(s.Entries) > 0 {
			out = append(out, s)
		}
	}
	return out
}
