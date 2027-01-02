package main

import (
	"net"
	"net/http"
	"time"
)

// What sessions started, on the local web page: /sessions and /sessions/left show what ptln ps
// shows, and their Stop buttons post to /api/processes/stop, which stops through the same
// procAuthorize and procStop as ptln ps stop, with the identity the page was shown. A request
// through the relay or from the phone is refused: only this machine's own browser stops anything.

// procWebAge is how old the last scan may be before a page load scans again.
const procWebAge = 30 * time.Second

type procWebSession struct {
	*procSession
	State   string `json:"state"` // working, needs you, idle, closed, or ""
	Glyph   string `json:"glyph"`
	Stop    int    `json:"stop"`    // what Stop all and a close stop
	Matched int    `json:"matched"` // folder and compose matches, which neither stops
}

func procWebRoutes(p *localPage) {
	p.read("/api/processes", func(w http.ResponseWriter, r *http.Request) {
		st, err := procCurrent(procWebAge)
		if err != nil {
			http.Error(w, "could not read what sessions started", http.StatusInternalServerError)
			return
		}
		open := procOpen(st)
		var all []procEntry
		for _, s := range open {
			all = append(all, s.Entries...)
		}
		procs, mb, containers := procTotals(all)
		left := 0
		for _, s := range procLeft(st) {
			left += len(s.Entries)
		}
		controlJSON(w, map[string]any{"sessions": procWebSessions(open), "summary": psSummary(procs, mb, containers, len(open)),
			"processes": procs, "containers": containers, "mem_mb": mb, "left": left, "updated_at": controlTime(st.At)})
	})
	p.read("/api/processes/left", func(w http.ResponseWriter, r *http.Request) {
		st, err := procCurrent(procWebAge)
		if err != nil {
			http.Error(w, "could not read what sessions started", http.StatusInternalServerError)
			return
		}
		controlJSON(w, map[string]any{"sessions": procWebSessions(procLeft(st)), "before": orEmptyEntries(st.Before),
			"updated_at": controlTime(st.At)})
	})
	p.change("/api/processes/stop", func(w http.ResponseWriter, r *http.Request) { procWebStop(p, w, r) })
}

// procWebSessions adds each session's state and what its Stop all would stop.
func procWebSessions(sessions []*procSession) []procWebSession {
	activity := loadWatcherState().Activity
	out := []procWebSession{}
	for _, s := range sessions {
		row := procWebSession{procSession: s}
		stop, matched := procStoppable(s.Entries)
		row.Stop, row.Matched = len(stop), matched
		switch {
		case !s.open():
			row.State, row.Glyph = "closed", "·"
		case activity[s.ID].State == "working":
			row.State, row.Glyph = "working", "/"
		case activity[s.ID].State == "approval":
			row.State, row.Glyph = "needs you", "‼"
		case activity[s.ID].State == "idle":
			row.State, row.Glyph = "idle", "·"
		}
		out = append(out, row)
	}
	return out
}

type procWebItem struct {
	PID       int    `json:"pid,omitempty"`
	Start     string `json:"start,omitempty"`
	Container string `json:"container,omitempty"`
}

func procWebStop(p *localPage, w http.ResponseWriter, r *http.Request) {
	if !procWebLocal(r) {
		http.Error(w, "refused: stopping is only from this machine's own browser", http.StatusForbidden)
		return
	}
	var in struct {
		Items []procWebItem `json:"items"`
	}
	// Stopping processes is a decision: an agent can mint a view-only sign-in with
	// `ptln web --print`, so only a ctrl-\ W sign-in may stop (loop_web_decide.go).
	if _, ok := webMayDecide(p, w, r, &in); !ok {
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 500 {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	want := make([]procEntry, 0, len(in.Items))
	for _, it := range in.Items {
		if (it.Container == "") == (it.PID <= 0 || it.Start == "") {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}
		want = append(want, procEntry{PID: it.PID, Start: it.Start, Container: it.Container})
	}
	st, err := procScanNow(time.Now()) // what is on a list now, not what the page was shown
	if err != nil {
		http.Error(w, "could not read what sessions started", http.StatusInternalServerError)
		return
	}
	ok, refused := procAuthorize(st, want, true)
	results := procStop(ok)
	_, _ = procScanNow(time.Now())
	lines := []string{}
	for _, res := range results {
		lines = append(lines, procStopLine(res))
	}
	controlJSON(w, map[string]any{"lines": lines, "freed": procFreed(results), "refused": len(refused)})
}

// procWebLocal is a request straight from this machine: a loopback peer and no proxy headers (the
// relay and anything else in between add them).
func procWebLocal(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "Forwarded", "Via", "X-Real-IP", "X-Forwarded-Host"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback()
}
