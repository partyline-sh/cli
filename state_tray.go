package main

import (
	"time"
)

// What `ptln state` tells the tray beyond the sessions: all read from this machine, with no request
// made anywhere (state.go says why). Each part is what a Partyline screen already shows, read the
// same way.

type stateLoops struct {
	NeedYou int `json:"need_you"`
	Running int `json:"running"`
}

type stateLimit struct {
	Label string `json:"label"`
	Five  *int   `json:"five_hour,omitempty"`
	Week  *int   `json:"week,omitempty"`
}

type stateBoundaries struct {
	Count   int `json:"count"`
	Restart int `json:"restart"`
}

type statePhone struct {
	Paired int  `json:"paired"`
	Relay  bool `json:"relay"`
}

type stateWeb struct {
	Running bool   `json:"running"`
	Address string `json:"address,omitempty"`
	Blocked int    `json:"blocked,omitempty"` // the port another program holds (web_port.go)
}

// stateLiveSessions is the engines' sessions, for the path without the tmux server; a variable
// for tests.
var stateLiveSessions = collectSessions

// stateInBoundary: dir is in a data boundary, or that cannot be answered. A variable for tests.
var stateInBoundary = func(dir string) bool {
	b, err := boundaryForCached(dir)
	return err != nil || b != nil
}

// stateMenuItems is the sessions open in Partyline's tmux server with the ctrl-\ menu's statuses,
// worked out from the session scan all, or nil when the server is not up; a variable so tests
// give their own.
var stateMenuItems = func(all []aiSession) []tmuxMenuItem {
	if !tmuxServerUp() {
		return nil
	}
	items := tmuxMenuItems()
	applyMenuStatuses(items, tmuxSessionStatusesFrom(items, all))
	return items
}

// stateFromMenu is one row per open session, as the ctrl-\ menu lists them: engine, tab title,
// folder, state and since when. A session inside a data boundary carries no title.
func stateFromMenu(items []tmuxMenuItem, all []aiSession) []sessionState {
	byID := make(map[string]aiSession, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	var out []sessionState
	for _, it := range items {
		if it.paneID == "" || it.engine == "" || it.head != nil {
			continue
		}
		s := sessionState{ID: it.sessKey, Tool: it.engine, Dir: baseName(it.dir), Folder: it.dir, Tab: it.label, Pane: it.paneID, Status: it.status, Bound: it.bound.in}
		if s.ID == "" {
			s.ID = it.nativeID
		}
		if s.Status == "" {
			s.Status = "idle"
		}
		if sess := menuSession(it, byID, all); sess != nil && !s.Bound {
			s.Title = clipTitle(sess.Title)
		}
		if !it.since.IsZero() && !it.observed {
			s.Since = it.since.UTC().Format(time.RFC3339)
		}
		if s.Status == "active" {
			s.Elapsed = it.elapsed
		}
		out = append(out, s)
	}
	return out
}

// stateExtras fills in loops, allowances, boundaries, phone, the web page and the update notice.
func stateExtras(ms *machineState, items []tmuxMenuItem) {
	if c := readUpdateCache(); !updateChecksDisabled() && c.Latest != "" && versionLess(version, c.Latest) {
		ms.Update = c.Latest
	}
	rows := tabBoardRows(time.Now())
	loops := stateLoops{NeedYou: loopsNeedingYou(rows)}
	for _, r := range rows {
		if r.Section == tabInProgress || r.Section == tabInReview {
			loops.Running++
		}
	}
	ms.Loops = &loops
	now := time.Now()
	for _, r := range readMenuQuota([]limitAccount{{"claude", configHome("claude")}, {"codex", configHome("codex")}}) {
		l := stateLimit{Label: r.Label}
		if v, ok := quotaRemaining(r.Quota.Five, now); ok {
			l.Five = &v
		}
		if v, ok := quotaRemaining(r.Quota.Week, now); ok {
			l.Week = &v
		}
		if l.Five != nil || l.Week != nil {
			ms.Limits = append(ms.Limits, l)
		}
	}
	if set := loadBoundaries(); len(set.groups) > 0 {
		b := stateBoundaries{Count: len(set.groups)}
		for _, it := range items {
			if it.paneID != "" && it.stale {
				b.Restart++
			}
		}
		ms.Boundaries = &b
	}
	phones, _ := remotePhones()
	_, _, relayErr := loadRelay()
	if len(phones) > 0 || relayErr == nil {
		ms.Phone = &statePhone{Paired: len(phones), Relay: relayErr == nil}
	}
	// Running only when the listener proves it wrote the record, as `ptln web` checks: one
	// request on loopback, made by the watcher every stateSnapshotEvery, not by every reader.
	web := stateWeb{Blocked: webPortBlocked()}
	if port, ok := liveLocalPage(); ok {
		web = stateWeb{Running: true, Address: "127.0.0.1:" + port}
	}
	ms.Web = &web
}
