package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// What agent sessions started (`ptln ps`): the processes under each Partyline session pane, and
// later the containers it ran, kept per session in ~/.partyline/processes/<session>.json. A process
// is known by its PID and start time together, so a reused PID is never taken for the one recorded.
// The watcher scans (proc_watch.go); the merge is proc_scan.go; what is read from the machine is
// proc_collect.go. Nothing here stops anything.

const (
	procStartedHere = "started here"       // seen under the session's pane
	procByFolder    = "matched by folder"  // an orphan in the session's folder, started while only it was open there
	procByCompose   = "matched by compose" // a compose container, by folder and time (proc_docker.go)
)

// procEntry is one process or container on a session's list, or in "started before tracking".
type procEntry struct {
	PID      int      `json:"pid,omitempty"`
	Start    string   `json:"start,omitempty"` // UTC, to the second: with PID, the identity
	Command  string   `json:"command,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Ports    []int    `json:"ports,omitempty"`
	MemMB    int      `json:"mem_mb,omitempty"`
	Match    string   `json:"match,omitempty"`
	Detached bool     `json:"detached,omitempty"` // left the pane's tree; kept until it exits
	Probably []string `json:"probably,omitempty"` // started before tracking: the sessions it may be from
	// A container (proc_docker.go): the immutable ID is its identity, never the name.
	Container string `json:"container,omitempty"`
	Name      string `json:"name,omitempty"`
	Image     string `json:"image,omitempty"`
	Created   string `json:"created,omitempty"`
}

func (e procEntry) isContainer() bool { return e.Container != "" }

// ident is the entry's identity: PID and start time, or the container ID.
func (e procEntry) ident() string {
	if e.isContainer() {
		return "c:" + e.Container
	}
	return procIdent(e.PID, e.Start)
}

func procIdent(pid int, start string) string { return "p:" + itoa(pid) + "@" + start }

// matchedOnly: folder and compose matches are never stopped unless the person names or ticks them.
func (e procEntry) matchedOnly() bool { return e.Match == procByFolder || e.Match == procByCompose }

// procSession is one session's list. Closed is set when its pane went away: what remains is
// "left running".
type procSession struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Pane    string      `json:"pane,omitempty"`
	Tab     string      `json:"tab,omitempty"`
	Engine  string      `json:"engine,omitempty"`
	Repo    string      `json:"repo,omitempty"`
	Dir     string      `json:"dir,omitempty"`
	Opened  time.Time   `json:"opened"`
	Closed  time.Time   `json:"closed,omitzero"`
	Entries []procEntry `json:"entries"`
}

func (s *procSession) open() bool { return s.Closed.IsZero() }

// procState is everything known: every session's list and what was started before tracking.
type procState struct {
	At       time.Time      `json:"at"`
	Sessions []*procSession `json:"sessions"`
	Before   []procEntry    `json:"before"`
}

func procDir() string { return filepath.Join(stateDir(), "processes") }

var procFileUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func procFile(id string) string {
	return filepath.Join(procDir(), procFileUnsafe.ReplaceAllString(id, "_")+".json")
}

func procBeforePath() string { return filepath.Join(procDir(), "before.json") }

// procWithLock runs do holding the processes lock, so the watcher and a `ptln ps` never merge at once.
func procWithLock(do func() error) error {
	if err := os.MkdirAll(procDir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(procDir(), ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return do()
}

// procLoad reads every session's list and the last "started before tracking".
func procLoad() procState {
	var st procState
	files, _ := filepath.Glob(filepath.Join(procDir(), "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if f == procBeforePath() {
			var before procState
			if json.Unmarshal(b, &before) == nil {
				st.At, st.Before = before.At, before.Before
			}
			continue
		}
		var s procSession
		if json.Unmarshal(b, &s) == nil && s.ID != "" {
			st.Sessions = append(st.Sessions, &s)
		}
	}
	procSortSessions(st.Sessions)
	return st
}

func procSortSessions(list []*procSession) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].open() != list[j].open() {
			return list[i].open()
		}
		if !list[i].open() && !list[i].Closed.Equal(list[j].Closed) {
			return list[i].Closed.After(list[j].Closed)
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

// procSave writes each session's file only when it changed, removes the files of sessions no
// longer kept, and records "started before tracking" with the time of the scan.
func procSave(st procState) error {
	if err := os.MkdirAll(procDir(), 0o700); err != nil {
		return err
	}
	keep := map[string]bool{procBeforePath(): true}
	for _, s := range st.Sessions {
		if s.Entries == nil {
			s.Entries = []procEntry{}
		}
		path := procFile(s.ID)
		keep[path] = true
		if err := procWriteIfChanged(path, s); err != nil {
			return err
		}
	}
	files, _ := filepath.Glob(filepath.Join(procDir(), "*.json"))
	for _, f := range files {
		if !keep[f] {
			_ = os.Remove(f)
		}
	}
	before := st.Before
	if before == nil {
		before = []procEntry{}
	}
	return procWriteIfChanged(procBeforePath(), procState{At: st.At, Before: before})
}

func procWriteIfChanged(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
