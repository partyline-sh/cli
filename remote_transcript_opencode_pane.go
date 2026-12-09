package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Which opencode session a pane is showing. opencode reports no session id to what started it,
// so a pane's key is a launch placeholder or the id it was once opened on, and neither says what
// the process on screen holds now. The process does:
//
//   - `--session <id>` (or -s) on its command line names the session, unless --fork made a copy;
//   - otherwise the session must be the only one that process can have made: top-level, not
//     archived, in the process's own folder, and created since the process started.
//
// Anything else is no conversation. A session merely continued (--continue), one of two started
// in the same folder since the pane began, or a store that cannot be read, is not guessed at:
// the phone must never show another session's conversation.

// opencodeArgvSession is the session id an opencode command line names, or "".
func opencodeArgvSession(argv []string) (id string) {
	for i, arg := range argv {
		switch {
		case arg == "--fork":
			return ""
		case (arg == "--session" || arg == "-s") && i+1 < len(argv):
			id = argv[i+1]
		case strings.HasPrefix(arg, "--session="):
			id = strings.TrimPrefix(arg, "--session=")
		}
	}
	return id
}

// opencodeSessionIDs lists up to three ids of sessions matching where, from both generations.
func opencodeSessionIDs(path, where string) ([]string, error) {
	var tables, ids []string
	scan := func(into *[]string) func(*sql.Rows) error {
		return func(r *sql.Rows) error {
			var s string
			if err := r.Scan(&s); err != nil {
				return err
			}
			for _, have := range *into {
				if have == s {
					return nil
				}
			}
			*into = append(*into, s)
			return nil
		}
	}
	if err := sqliteQueryErr(path, `SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('session', 'session_v2')`, scan(&tables)); err != nil {
		return nil, err
	}
	for _, table := range tables {
		if err := sqliteQueryErr(path, fmt.Sprintf("SELECT id FROM %s WHERE %s LIMIT 3", table, where), scan(&ids)); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// opencodeIdentify names the session the opencode process agent shows, as the store it is in
// and its id, or says why it cannot. homes are the home folders whose stores are looked in.
func opencodeIdentify(agent *detectedAgent, cwd string, homes []string) (path, session, reason string) {
	id := opencodeArgvSession(agent.process.argv)
	where, none, many := "", "the session is not in the opencode store", "the session id is in more than one store"
	switch {
	case id != "" && !opencodeID.MatchString(id):
		return "", "", "the session id is not one opencode writes"
	case id != "":
		where = "id = " + sqlText(id)
	case cwd == "" || agent.process.started.IsZero():
		return "", "", "the folder or start time of the pane's opencode is not known"
	default:
		dirs := sqlText(filepath.Clean(cwd))
		if real, err := filepath.EvalSymlinks(cwd); err == nil && real != filepath.Clean(cwd) {
			dirs += ", " + sqlText(real)
		}
		// ps reports the start to the second.
		where = fmt.Sprintf("parent_id IS NULL AND time_archived IS NULL AND directory IN (%s) AND time_created >= %d",
			dirs, agent.process.started.Add(-time.Second).UnixMilli())
		none, many = "no opencode session was started in this folder since the pane's opencode started",
			"more than one opencode session was started in this folder since the pane's opencode started"
	}
	found := 0
	for _, home := range homes {
		db := opencodeDB(home)
		if _, err := os.Stat(db); err != nil {
			continue
		}
		ids, err := opencodeSessionIDs(db, where)
		if err != nil {
			// A store that cannot be read may hold the session, or a second candidate.
			return "", "", "opencode store could not be read"
		}
		if found += len(ids); len(ids) > 0 {
			path, session = db, ids[0]
		}
	}
	switch {
	case found == 0:
		return "", "", none
	case found > 1:
		return "", "", many
	}
	return path, session, ""
}

// opencodeAgentState is the conversation of the opencode process agent, or nil and the reason.
func opencodeAgentState(agent *detectedAgent) (*transcriptState, string) {
	cwd := ""
	if opencodeArgvSession(agent.process.argv) == "" {
		cwd, _ = detectedProcessCwd(agent.process.pid)
	}
	var homes []string
	for _, root := range loadSessionRoots() {
		homes = append(homes, root.Home)
	}
	path, session, reason := opencodeIdentify(agent, cwd, homes)
	if session == "" {
		return nil, reason
	}
	// The session the process names may have been started in another folder: the folder the
	// store records for it is asked about too (boundary_phone_opencode.go).
	if !remoteOpencodeOutside(path, session) {
		return nil, "the session's folder is in a data boundary, or whether it is cannot be answered"
	}
	return opencodeTranscriptState(path, session)
}

// opencodeDetectedState answers detectedTranscriptState for opencode: as there, the pane must
// hold the same process after the read as before it. The reason for a missing conversation
// stays on this computer; the phone shows a session with no conversation yet.
func opencodeDetectedState(pane string, agent *detectedAgent, target string) (*transcriptState, string, error) {
	state, _ := opencodeAgentState(agent)
	if current, err := paneAgent(pane); err != nil || current == nil || current.target() != target {
		return nil, "", errors.New("agent changed")
	}
	return state, target, nil
}

// opencodeDetectedEntries is the same for a phone that does not use the index.
func opencodeDetectedEntries(pane string, agent *detectedAgent, target string) ([]transcriptEntry, error) {
	state, _, err := opencodeDetectedState(pane, agent, target)
	if err != nil || state == nil {
		return nil, err
	}
	return boundTranscript(state.entries), nil
}

// opencodePaneState is for a pane whose own spec names opencode. Its key is not evidence of the
// session (see above), so the process in the pane is asked, exactly as for a detected one.
func opencodePaneState(pane string) (*transcriptState, error) {
	agent, err := paneAgent(pane)
	if err != nil || agent == nil || agent.engine != "opencode" {
		return nil, nil
	}
	state, _, err := opencodeDetectedState(pane, agent, agent.target())
	return state, err
}

func opencodePaneEntries(pane string) (any, error) {
	state, err := opencodePaneState(pane)
	if err != nil || state == nil {
		return nil, err
	}
	return boundTranscript(state.entries), nil
}
