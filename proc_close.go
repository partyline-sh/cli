package main

import (
	"fmt"
	"time"
)

// Closing a session from the computer cleans up after it. Exactly two closes do this: the Sessions
// tab's x (menuPick) and the web Boundaries page's "close a session" step (boundaryWebClose). Both
// call procCloseSession. Closes from the phone (remote_session_manager.go, remote_terminal_close.go,
// remote_controls.go), the close that rolls back a failed start, and a pane that dies on its own
// stop nothing: the next scan finds the pane gone and its entries are left running.

// procCloseNow is the clock and procCloseScan the fresh scan; variables so tests hold them.
var (
	procCloseNow  = time.Now
	procCloseScan = procScanNow
)

// procCloseSession scans the pane's tree now (not the last periodic scan) so a child started since
// is on the list, closes the pane with close, and once that succeeded stops what remains, folder and
// compose matches left alone. A close that fails stops nothing.
func procCloseSession(pane string, close func() error) ([]procStopped, error) {
	var stop []procEntry
	if st, err := procCloseScan(procCloseNow()); err == nil {
		for _, s := range st.Sessions {
			if s.Pane == pane && s.open() {
				stop, _ = procStoppable(s.Entries)
			}
		}
	}
	if err := close(); err != nil {
		return nil, err
	}
	if len(stop) == 0 {
		return nil, nil
	}
	results := procStop(stop)
	_, _ = procCloseScan(procCloseNow())
	return results, nil
}

// procStopsText is what a close plan says it stops, from the last scan; "" for nothing.
func procStopsText(pane string) string {
	stop, matched := procRunningFor(procLoad(), pane)
	if len(stop) == 0 && matched == 0 {
		return ""
	}
	text := fmt.Sprintf("Closing it stops %d running", len(stop))
	if matched > 0 {
		text += fmt.Sprintf(" (%d matched by folder or compose %s left alone)", matched, plural(matched, "is", "are"))
	}
	return text + "."
}

// procRunningFor is what a pane's session has running now, as the last scan left it: the count
// the close confirmations name.
func procRunningFor(st procState, pane string) (stop []procEntry, matched int) {
	for _, s := range st.Sessions {
		if s.Pane == pane && s.open() {
			return procStoppable(s.Entries)
		}
	}
	return nil, 0
}
