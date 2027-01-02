package main

import (
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Orphans: processes whose parent is PID 1 that no list holds. An agent's `cmd &` reparents within
// milliseconds, so no scan sees the parent link, and macOS does not let ps read another process's
// environment. An orphan is matched by folder to a session when its working folder is inside that
// session's folder and it started while that session was open and was the only Partyline session
// there. Otherwise it is "started before tracking", with the sessions it may be from.

// match fills in working folders (one batched call), matches orphans by folder and lists the rest.
func (t *procTracker) match(st *procState, table map[int]procInfo, tracked map[string]bool, servers map[int]bool, listen map[int][]int, col procCollector, now time.Time) {
	var orphans []procInfo
	for pid, p := range table {
		if p.PPID == 1 && !tracked[procIdent(pid, p.Start)] && pid != t.self && !servers[pid] && !procSystem(p.Command) {
			orphans = append(orphans, p)
		}
	}
	var ask []int
	for _, s := range st.Sessions {
		for _, e := range s.Entries {
			if !e.isContainer() && t.dirs[e.ident()] == "" {
				ask = append(ask, e.PID)
			}
		}
	}
	for _, p := range orphans {
		if t.dirs[procIdent(p.PID, p.Start)] == "" {
			ask = append(ask, p.PID)
		}
	}
	if len(ask) > 0 {
		sort.Ints(ask)
		for pid, dir := range col.cwd(ask) {
			if p, ok := table[pid]; ok {
				t.dirs[procIdent(pid, p.Start)] = dir
			}
		}
	}
	live := map[string]bool{}
	for _, s := range st.Sessions {
		for i, e := range s.Entries {
			if !e.isContainer() {
				live[e.ident()] = true
				s.Entries[i].Dir = t.dirs[e.ident()]
			}
		}
	}
	sort.Slice(orphans, func(i, j int) bool {
		return orphans[i].Start > orphans[j].Start || orphans[i].Start == orphans[j].Start && orphans[i].PID < orphans[j].PID
	})
	for _, p := range orphans {
		id := procIdent(p.PID, p.Start)
		live[id] = true
		e := procEntry{PID: p.PID, Start: p.Start, Command: p.Command, Dir: t.dirs[id], Ports: listen[p.PID], MemMB: int(p.MemKB / 1024)}
		at, _ := time.Parse(time.RFC3339, p.Start)
		owners := procFolderOwners(st.Sessions, e.Dir, at, now)
		if len(owners) == 1 {
			e.Match = procByFolder
			owners[0].Entries = append(owners[0].Entries, e)
			continue
		}
		for _, s := range owners {
			e.Probably = append(e.Probably, s.Name)
		}
		st.Before = append(st.Before, e)
	}
	for id := range t.dirs { // forget the folders of processes that are gone
		if !live[id] {
			delete(t.dirs, id)
		}
	}
}

// procFolderOwners is every session whose folder holds dir and that was open when a process
// started at at.
func procFolderOwners(sessions []*procSession, dir string, at, now time.Time) []*procSession {
	if dir == "" || at.IsZero() {
		return nil
	}
	var out []*procSession
	for _, s := range sessions {
		if s.Dir == "" || (filepath.Clean(dir) != filepath.Clean(s.Dir) && !pathUnder(dir, s.Dir)) {
			continue
		}
		end := s.Closed
		if end.IsZero() {
			end = now
		}
		if !at.Before(s.Opened) && !at.After(end) {
			out = append(out, s)
		}
	}
	return out
}

// procSystem: a program the system or an app bundle runs (on macOS every app is a child of
// launchd), never something an agent started from a shell.
func procSystem(command string) bool {
	for _, prefix := range []string{"/System/", "/usr/libexec/", "/usr/sbin/", "/sbin/", "/Library/Apple/"} {
		if strings.HasPrefix(command, prefix) {
			return true
		}
	}
	return strings.Contains(command, ".app/Contents/")
}
