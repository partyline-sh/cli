package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Noticing, after launch, a session that is on a model its boundary does not list.
//
// The launch rule decides what a session starts on. A model changed inside the session (/model),
// an engine default that moved, or a project file edited afterwards is seen only in the engine's
// own store, where it records the model actually used: Claude's and Codex's histories
// (latestTranscriptModel) and opencode's database (llms_opencode_model.go). Where a store says
// nothing (gemini, antigravity, goose, an unreadable or locked store) the model is not known and
// nothing is marked.
//
// A session found outside is marked in the ctrl-\ menu, listed by `ptln boundary check`, and
// reported once through a notice. Partyline does not stop it.

// boundaryMark is what is known of one open session and the boundary its folder is in.
type boundaryMark struct {
	in      bool   // its folder is in a boundary, or that could not be answered
	path    string // the boundary's path; "" when membership could not be answered
	group   string // the boundary the folder belongs to (boundaryGroup.key)
	label   string // what the row shows beside the lock: the boundary's label, else its folder's name
	allows  string // the boundary's models, as the detail line names them
	model   string // the model the engine's store says it is on; "" when not known
	outside bool   // that model matches none of the boundary's patterns
}

// boundaryMarkFor answers for one session row. live is the model its Claude or Codex history
// names (menuLiveModel), "" when there is none.
func boundaryMarkFor(it tmuxMenuItem, live string) boundaryMark {
	if it.paneID == "" || it.dir == "" {
		return boundaryMark{}
	}
	b, err := boundaryForCached(it.dir)
	switch {
	case err != nil:
		return boundaryMark{in: true, label: "boundary not readable", allows: "nothing until `ptln boundary ls` is clean"}
	case b == nil:
		return boundaryMark{}
	}
	mark := boundaryMark{in: true, path: b.Path, group: b.Group, label: b.Label, allows: policyText(b.ModelsMode, b.Models, "model"), model: live}
	if mark.label == "" {
		mark.label = filepath.Base(b.Path)
	}
	if mark.model == "" && it.engine == "opencode" {
		home := it.accountHome
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		id := ""
		if strings.HasPrefix(it.sessKey, "ses_") { // opencode's own session id, recorded when it was resumed
			id = it.sessKey
		}
		mark.model = opencodeSessionModel(home, id, it.dir)
	}
	mark.outside = mark.model != "" && !b.allowsModel(mark.model) && !boundaryAliasResolves(it, b, mark.model)
	return mark
}

func boundaryReportedPath() string { return filepath.Join(stateDir(), "boundary-outside.json") }

// boundaryReportOutside tells the person once, through a notice, that a session is on a model
// outside its boundary. Once is per session, model and boundary: a second model is a second fact.
func boundaryReportOutside(it tmuxMenuItem, mark boundaryMark) {
	who := it.sessKey
	if who == "" {
		who = it.engine + "\x00" + it.dir
	}
	key := who + "\x00" + mark.model + "\x00" + mark.path
	var told []string
	if b, err := os.ReadFile(boundaryReportedPath()); err == nil {
		_ = json.Unmarshal(b, &told)
	}
	if slices.Contains(told, key) {
		return
	}
	if len(told) > 500 {
		told = told[len(told)-500:]
	}
	if b, err := json.Marshal(append(told, key)); err != nil || relayPrivateFile(boundaryReportedPath(), b) != nil {
		return // not recorded: say nothing now rather than the same thing on every look
	}
	name := strings.TrimSpace(it.label)
	if it.num != "" {
		name = "tab " + it.num + " (" + name + ")"
	}
	postNotice(name + " is OUTSIDE ITS BOUNDARY: its engine records it on " + mark.model + ", and the boundary " + mark.path + " allows only " + mark.allows +
		". Partyline has not stopped it. Close it, put it back on an allowed model, or change the boundary. `ptln boundary check " + it.dir + "` shows the boundary and its sessions.")
	showNotices(false)
}

// boundaryOpenSessions is every open session whose folder is in a boundary, with its mark: what
// `ptln boundary check` lists and the watcher looks through. A variable so a test can stand in
// for tmux and the engines' stores.
var boundaryOpenSessions = func() (rows []tmuxMenuItem) {
	all, _, _ := loadLauncherSnapshot()
	byID := make(map[string]aiSession, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	for _, it := range tmuxMenuItems() {
		live := ""
		if it.paneID != "" && accountEnv(it.engine) != "" {
			live = menuLiveModel(it, byID, all)
		}
		if it.bound = boundaryMarkFor(it, live); it.bound.in {
			rows = append(rows, it)
		}
	}
	return rows
}

// boundaryWatchEvery is how often the watcher looks at the open sessions of a boundary.
const boundaryWatchEvery = 30 * time.Second

// boundaryWatcher returns the watcher's tick: while any boundary is declared, every
// boundaryWatchEvery, each open session in one is looked at and one found outside is reported.
func boundaryWatcher() func() {
	var last time.Time
	return func() {
		if time.Since(last) < boundaryWatchEvery || !boundariesDeclared() {
			return
		}
		last = time.Now()
		for _, it := range boundaryOpenSessions() {
			if it.bound.outside {
				boundaryReportOutside(it, it.bound)
			}
		}
	}
}
