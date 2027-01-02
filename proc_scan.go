package main

import (
	"os"
	"path/filepath"
	"sort"
	"time"
)

// One scan merged into what is known. Every pane's descendants are claimed for its session; an
// entry stays on its list after it leaves the pane's tree ("detached") and is dropped only when its
// identity is gone; a session whose pane went away is closed and what remains is left running.
// Orphans nobody claimed are matched by folder (proc_match.go) or listed as started before tracking.

// procPane is one Partyline session pane, as list-panes gives it.
type procPane struct {
	ID, Session, Name, Tab, Dir, Engine string
	PID                                 int
}

// procClosedKept is how long a closed session with nothing left is kept, for folder matching.
const procClosedKept = 24 * time.Hour

// procTracker holds what a scan keeps between scans: working folders, by identity.
type procTracker struct {
	dirs map[string]string
	self int // this process: never listed
}

func newProcTracker() *procTracker { return &procTracker{dirs: map[string]string{}, self: os.Getpid()} }

// scan merges one reading of the machine into prev. panesKnown is false when the pane list could
// not be read: no session is closed on that.
func (t *procTracker) scan(prev procState, panes []procPane, panesKnown bool, col procCollector, now time.Time) (procState, error) {
	table, err := col.table()
	if err != nil {
		return prev, err
	}
	children := map[int][]int{}
	for pid, p := range table {
		children[p.PPID] = append(children[p.PPID], pid)
	}
	byID := map[string]*procSession{}
	for _, s := range prev.Sessions {
		byID[s.ID] = s
	}
	tracked := map[string]bool{}
	for _, s := range prev.Sessions {
		for _, e := range s.Entries {
			tracked[e.ident()] = true
		}
	}
	under := map[string]map[int]bool{} // session → the pids in its pane's tree now
	servers := map[int]bool{}          // the tmux server: the panes' parent
	for _, p := range panes {
		s := byID[p.Session]
		if s == nil {
			s = &procSession{ID: p.Session, Opened: now}
			if root, ok := table[p.PID]; ok {
				if at, err := time.Parse(time.RFC3339, root.Start); err == nil {
					s.Opened = at
				}
			}
			byID[p.Session] = s
		}
		s.Name, s.Pane, s.Tab, s.Dir, s.Closed = p.Name, p.ID, p.Tab, p.Dir, time.Time{}
		s.Repo, s.Engine = filepath.Base(p.Dir), p.Engine
		if root, ok := table[p.PID]; ok {
			servers[root.PPID] = true
		}
		tree := procDescendants(children, p.PID)
		under[s.ID] = tree
		for _, pid := range procSorted(tree) {
			info := table[pid]
			id := procIdent(pid, info.Start)
			if tracked[id] {
				continue
			}
			tracked[id] = true
			s.Entries = append(s.Entries, procEntry{PID: pid, Start: info.Start, Command: info.Command, Match: procStartedHere})
		}
	}
	listen := col.listen()
	var next []*procSession
	for _, s := range byID {
		if panesKnown && under[s.ID] == nil && s.open() {
			s.Closed = now
		}
		kept := s.Entries[:0]
		for _, e := range s.Entries {
			if e.isContainer() {
				kept = append(kept, e)
				continue
			}
			info, ok := table[e.PID]
			if !ok || info.Start != e.Start {
				continue // exited: a PID with another start time is another process
			}
			e.Command, e.MemMB, e.Ports = info.Command, int(info.MemKB/1024), listen[e.PID]
			e.Detached = e.Match == procStartedHere && !under[s.ID][e.PID]
			kept = append(kept, e)
		}
		s.Entries = kept
		if !s.open() && len(s.Entries) == 0 && now.Sub(s.Closed) > procClosedKept {
			continue
		}
		next = append(next, s)
	}
	procSortSessions(next)
	st := procState{At: now, Sessions: next}
	t.match(&st, table, tracked, servers, listen, col, now)
	if col.docker != nil {
		t.containers(&st, col.docker(), now)
	}
	return st, nil
}

// procDescendants is every process under root, root itself not included.
func procDescendants(children map[int][]int, root int) map[int]bool {
	seen := map[int]bool{}
	queue := append([]int(nil), children[root]...)
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] || pid == root {
			continue
		}
		seen[pid] = true
		queue = append(queue, children[pid]...)
	}
	return seen
}

func procSorted(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for pid := range set {
		out = append(out, pid)
	}
	sort.Ints(out)
	return out
}
