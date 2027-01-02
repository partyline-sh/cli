package main

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// The scan as the watcher runs it: every "Process scan interval" (60 s unless set, 10–600 s), not
// every tick, and once at start, so the trees of sessions already open are claimed at once.

// procPanes lists the Partyline session panes: the Partyline tmux session only (contractors are the
// loop's). known is false when the list could not be read; with no server, nothing is open.
var procPanes = func() (panes []procPane, known bool) {
	if !tmuxServerUp() {
		return nil, true
	}
	format := "#{pane_id}\t#{pane_pid}\t#{window_name}\t#{pane_current_path}\t#{@ptln_spec}\t#{?@ptln_key,#{@ptln_key},#{@ptln_terminal_id}}"
	out, err := tmuxCmd("list-panes", "-s", "-t", "="+tmuxSessionName+":", "-F", format).Output()
	if err != nil {
		return nil, false
	}
	return parseProcPanes(string(out)), true
}

// parseProcPanes keeps the panes Partyline started (those with a spec).
func parseProcPanes(out string) []procPane {
	var panes []procPane
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 || f[4] == "" {
			continue
		}
		pid, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		sp, _ := decodePaneSpec(f[4])
		p := procPane{ID: f[0], PID: pid, Tab: f[2], Dir: sp.Dir, Session: f[5], Name: sp.Label, Engine: sp.Engine}
		if p.Dir == "" {
			p.Dir = f[3]
		}
		if p.Session == "" {
			p.Session = "pane:" + f[0]
		}
		if p.Name == "" {
			p.Name = f[2]
		}
		panes = append(panes, p)
	}
	return panes
}

var (
	procTrackerMain = newProcTracker() // the folders it keeps live as long as this process
	procCollect     = procMachine      // a variable so tests read fixtures
)

// procScanNow scans and saves under the lock, and returns what is known now.
func procScanNow(now time.Time) (procState, error) {
	var st procState
	err := procWithLock(func() error {
		panes, known := procPanes()
		next, err := procTrackerMain.scan(procLoad(), panes, known, procCollect(), now)
		if err != nil {
			return err
		}
		st = next
		return procSave(next)
	})
	return st, err
}

// procCurrent is what is known, scanning first when the last scan is older than maxAge.
func procCurrent(maxAge time.Duration) (procState, error) {
	st := procLoad()
	if maxAge > 0 && !st.At.IsZero() && time.Since(st.At) < maxAge {
		return st, nil
	}
	return procScanNow(time.Now())
}

// procTicker runs a scan when the interval has passed since the last one.
type procTicker struct {
	last  time.Time
	every func() time.Duration
	run   func(now time.Time)
}

func (p *procTicker) tick(now time.Time) {
	if !p.last.IsZero() && now.Sub(p.last) < p.every() {
		return
	}
	p.last = now
	p.run(now)
}

// procWatchTick is the watcher's: the interval read from the settings each tick, so a change saved
// on the web page or in the popup reaches the next scan; one scan at a time, off the tick.
func procWatchTick() func() {
	if testing.Testing() {
		// The scan runs off the tick and would outlive a watcher test, writing into its HOME
		// while the test removes it; tests drive procTicker and procScanNow directly.
		return func() {}
	}
	busy := make(chan struct{}, 1)
	t := &procTicker{
		every: func() time.Duration { s, _ := loadSettings(); return procScanInterval(s) },
		run: func(now time.Time) {
			select {
			case busy <- struct{}{}:
				go func() {
					defer func() { <-busy }()
					_ = procEnsureWrappers() // the docker wrapper sessions find first on PATH
					_, _ = procScanNow(now)
				}()
			default:
			}
		},
	}
	return func() { t.tick(time.Now()) }
}
