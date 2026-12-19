package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-runewidth"
)

// The work a session has handed off, listed under its row (tmux_menu_accordion.go). Three
// sources, each a record the work itself leaves; nothing is guessed and nothing new runs:
//
//   - Claude Code subagents: <history>/subagents/agent-<id>.meta.json beside the session's file
//     names each one (its description, how it was asked for) and is marked finished when it ends.
//     A Claude Code that predates the mark writes no ending, so one of those counts as working
//     only while its own history is still being written. "Written" is the time of the history's
//     newest record, never the file's mtime: a resume of the session rewrites every subagent's
//     files (and drops the finished mark from their records), and a history that ends on the
//     subagent's final answer is finished whatever its record says.
//   - Claude Code background commands: read with the turn (claudeTurnExtras).
//   - Partyline's own loop agents (builders, reviewers, arbiters): ~/.partyline/contractors,
//     each naming the session whose loop it serves.
//
// Codex and opencode record nothing here that says a subagent is running, so they show none.

// menuSub is one line under a session: a subagent, a background command or a loop's agent.
type menuSub struct {
	kind  string // "subagent", "command", or a contractor's role
	desc  string
	state string // "working" or "done"
}

const (
	// subQuiet is how long a subagent with no finished mark may go without writing before it
	// stops counting: one from a Claude Code that writes the mark, and one from before it.
	subQuietMarked   = 30 * time.Minute
	subQuietUnmarked = 2 * time.Minute
	subDescMax       = 60
	subMetaMax       = 64 << 10 // bytes: the largest record read
)

var subMetaCache = struct {
	sync.Mutex
	files map[string]subMeta
}{files: map[string]subMeta{}}

type subMeta struct {
	size             int64
	mod              time.Time
	desc             string
	marked, finished bool
}

// claudeSubagents is the subagents of the Claude session whose history is at store that are
// working at now. Only the folder's listing and the records of subagents written to lately are
// read; a record is read again only when it changed.
func claudeSubagents(store string, now time.Time) []menuSub {
	dir := filepath.Join(strings.TrimSuffix(store, ".jsonl"), "subagents")
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []menuSub
	for _, e := range names {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		fi, err := e.Info()
		if err != nil || now.Sub(fi.ModTime()) > subQuietMarked {
			continue // the mtime is never older than the last write: nothing newer to read
		}
		// How long it has been quiet is read from its history's own newest record, not the
		// mtime: resuming the session touches every subagent's files (history_last_record.go).
		// A history that ends on the subagent's final answer is finished whatever its record says.
		history := filepath.Join(dir, name)
		last := fi.ModTime()
		if rec := historyLastRecord(history); rec.ok {
			if rec.final {
				continue
			}
			last = historyWrittenAt(history, fi.ModTime())
		}
		if now.Sub(last) > subQuietMarked {
			continue
		}
		meta, ok := readSubMeta(filepath.Join(dir, strings.TrimSuffix(name, ".jsonl")+".meta.json"))
		if !ok || meta.finished || !meta.marked && now.Sub(last) > subQuietUnmarked {
			continue
		}
		out = append(out, menuSub{kind: "subagent", desc: meta.desc, state: "working"})
	}
	return out
}

func readSubMeta(path string) (subMeta, bool) {
	// A record is a small regular file. Anything else under that name (a link, a pipe, a device,
	// something huge) is not read.
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > subMetaMax {
		return subMeta{}, false
	}
	subMetaCache.Lock()
	held, ok := subMetaCache.files[path]
	subMetaCache.Unlock()
	if ok && held.size == fi.Size() && held.mod.Equal(fi.ModTime()) {
		return held, true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return subMeta{}, false
	}
	var rec struct {
		Description string `json:"description"`
		Shape       string `json:"requestShape"`
		Finished    bool   `json:"finished"`
	}
	if json.Unmarshal(b, &rec) != nil {
		return subMeta{}, false
	}
	meta := subMeta{size: fi.Size(), mod: fi.ModTime(), desc: subDesc(rec.Description), marked: rec.Shape != "", finished: rec.Finished}
	subMetaCache.Lock()
	if len(subMetaCache.files) > 2048 {
		subMetaCache.files = map[string]subMeta{}
	}
	subMetaCache.files[path] = meta
	subMetaCache.Unlock()
	return meta, true
}

// subDesc is a description on one row: it is model-written text.
func subDesc(s string) string {
	return runewidth.Truncate(strings.Join(strings.Fields(termSafe(s)), " "), subDescMax, "…")
}

// contractorSubs is the loop agents running for the session row it: a contractor names its parent
// by the session's key or by its pane.
func contractorSubs(it tmuxMenuItem, all []*contractor) []menuSub {
	var out []menuSub
	for _, c := range all {
		if c.State != "running" || c.Parent == "" {
			continue
		}
		if c.Parent != "pane:"+it.paneID && (it.sessKey == "" || c.Parent != it.sessKey) && (it.nativeID == "" || c.Parent != it.nativeID) {
			continue
		}
		desc := subDesc(c.Title)
		if c.Loop != "" {
			desc = subDesc(c.Loop + " · " + c.Title)
		}
		out = append(out, menuSub{kind: termSafe(c.Role), desc: desc, state: "working"})
	}
	return out
}

// genericSubs is subs with nothing named: what a session in a data boundary shows.
func genericSubs(subs []menuSub) []menuSub {
	if len(subs) == 0 {
		return nil
	}
	out := make([]menuSub, len(subs))
	for i, s := range subs {
		out[i] = menuSub{kind: s.kind, state: s.state}
	}
	return out
}

// menuActivityStates adds to the scan's answer what each session's own records say: what a
// working session is doing, and the work it has handed off. found is each pane's history, doing
// the watcher's last tool call for it. A session in a boundary, or one whose membership could not
// be read, is told in generic words only.
func menuActivityStates(items []tmuxMenuItem, out menuStatuses, found map[string]*aiSession, doing map[string]string, contractors []*contractor, now time.Time) {
	for _, it := range items {
		if it.paneID == "" {
			continue
		}
		state, ok := out[it.paneID]
		if !ok {
			state = out[it.sessKey]
		}
		next := menuActivityState(it, state, found[it.paneID], doing[it.paneID], contractors, now)
		if ok || next.detail != state.detail || len(next.subs) > 0 {
			out[it.paneID] = next
		}
	}
}

// menuActivityState is state with the row's activity and handed-off work filled in.
func menuActivityState(it tmuxMenuItem, state menuSessionState, sess *aiSession, doing string, contractors []*contractor, now time.Time) menuSessionState {
	generic := state.bound.in
	var subs []menuSub
	if state.status == "active" && doing != "" && !generic {
		state.detail = doing // the watcher's reading, where the history below says nothing
	}
	if sess != nil {
		act, ok := menuActivity(*sess)
		if words := act.words(generic); ok && state.status == "active" && words != "" {
			state.detail = words
		}
		if sess.Tool == "claude" {
			subs = append(claudeSubagents(sess.storePath, now), act.background...)
		}
	}
	subs = append(subs, contractorSubs(it, contractors)...)
	if generic {
		subs = genericSubs(subs)
	}
	state.subs = subs
	return state
}

// menuDropNamed takes off every session row what the last scan named: the activity's words and
// the descriptions of handed-off work. For the moment a boundary changes, before the next scan.
func menuDropNamed(items []tmuxMenuItem) {
	for i := range items {
		items[i].activity, items[i].subs = "", genericSubs(items[i].subs)
	}
}
