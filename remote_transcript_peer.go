package main

import (
	"encoding/json"
	"errors"
	"strings"

	"partyline.sh/partyline/internal/remote"
)

// paneTranscriptState finds the session file behind a pane the way remoteTranscript does.
// A nil state with a nil error means the pane has no readable transcript right now.
func paneTranscriptState(pane string, detect bool) (*transcriptState, string, error) {
	if err := remotePaneAccess(pane); err != nil {
		return nil, "", err
	}
	inventory, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		return nil, "", err
	}
	for _, row := range inventory.([]map[string]string) {
		if row["pane"] != pane {
			continue
		}
		if row["detected"] == "true" {
			if !detect {
				return nil, "", nil
			}
			return detectedTranscriptState(pane, row["agentTarget"])
		}
		if row["engine"] == "opencode" {
			state, err := opencodePaneState(pane)
			return state, "", err
		}
		if row["key"] == "" || strings.HasPrefix(row["key"], "new-") || (row["engine"] != "claude" && row["engine"] != "codex") {
			return nil, "", nil
		}
		s := remoteTranscriptOutside(locateTranscript(row["key"], row["engine"]))
		if s == nil {
			return nil, "", nil
		}
		state, err := loadTranscriptState(s.storePath, s.Tool)
		return state, "", err
	}
	return nil, "", errors.New("pane unavailable")
}

// detectedTranscriptState mirrors detectedTranscript: the agent must be the same process
// before and after the read, or the rows may belong to a different conversation.
func detectedTranscriptState(pane, target string) (*transcriptState, string, error) {
	agent, err := paneAgent(pane)
	if err != nil || agent == nil || agent.target() != target {
		return nil, "", errors.New("agent changed")
	}
	if agent.engine == "opencode" {
		return opencodeDetectedState(pane, agent, target)
	}
	if agent.engine != "claude" && agent.engine != "codex" {
		return nil, target, nil
	}
	cwd, err := detectedProcessCwd(agent.process.pid)
	if err != nil {
		return nil, target, nil
	}
	var state *transcriptState
	if session := locateAuthorizedTranscript(agent, cwd, pane); session != nil {
		if state, err = loadTranscriptState(session.storePath, session.Tool); err != nil {
			return nil, "", err
		}
	}
	if current, err := paneAgent(pane); err != nil || current == nil || current.target() != target {
		return nil, "", errors.New("agent changed")
	}
	return state, target, nil
}

// transcriptPeers holds, per phone and pane, the last version that phone was sent.
type transcriptPeers map[string]map[string]*transcriptPeerCursor

func (t transcriptPeers) cursor(route, pane string) *transcriptPeerCursor {
	if t[route] == nil {
		t[route] = map[string]*transcriptPeerCursor{}
	}
	if t[route][pane] == nil {
		if len(t[route]) >= 64 {
			for k := range t[route] {
				delete(t[route], k)
				break
			}
		}
		t[route][pane] = &transcriptPeerCursor{}
	}
	return t[route][pane]
}

// snapshot answers transcript:<pane> for an indexed phone.
func (t transcriptPeers) snapshot(route, topic string, detect bool) (any, error) {
	pane := strings.TrimPrefix(topic, "transcript:")
	state, target, err := paneTranscriptState(pane, detect)
	if err != nil || state == nil {
		if err == nil && target != "" {
			return transcriptView{Target: target, Mode: "tail", Entries: []indexedEntry{}}, nil
		}
		return nil, err
	}
	v := state.view(t.cursor(route, pane))
	v.Target = target
	return v, nil
}

// command handles transcript_cursor and transcript_page. Both only read.
func (t transcriptPeers) command(route string, detect bool, m remote.Message) remote.Message {
	if err := remoteRequestAccess(m); err != nil {
		return remoteAccessResult(route, m, err)
	}
	result := remote.Message{Type: "input_result", ID: m.ID, Pane: m.Pane, Status: "refused"}
	if m.ID == "" || len(m.ID) > 128 || !remoteSessionPane.MatchString(m.Pane) {
		result.Reason = "invalid request"
		return result
	}
	raw, _ := json.Marshal(m.Data)
	switch m.Type {
	case "transcript_cursor":
		var c transcriptPeerCursor
		if json.Unmarshal(raw, &c) != nil || len(c.Conversation) > 64 || len(c.Epoch) > 64 {
			result.Reason = "invalid cursor"
			return result
		}
		*t.cursor(route, m.Pane) = c
		result.Status = "ok"
	case "transcript_page":
		var req struct {
			Conversation string `json:"conversation"`
			Before       int    `json:"before"`
		}
		if json.Unmarshal(raw, &req) != nil || req.Before < 0 {
			result.Reason = "invalid page"
			return result
		}
		state, target, err := paneTranscriptState(m.Pane, detect)
		if err != nil || state == nil {
			result.Reason = "unavailable"
			return result
		}
		if req.Conversation != state.conversation {
			result.Reason = errTranscriptConversation.Error()
			return result
		}
		entries, err := state.page(req.Before)
		if err != nil {
			result.Reason = "unavailable"
			return result
		}
		result.Status = "ok"
		result.Data = transcriptView{Conversation: state.conversation, Epoch: state.epoch, Version: state.version, Total: state.total, Entries: entries, Target: target}
	}
	return result
}

func paneAgent(pane string) (*detectedAgent, error) {
	b, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{pane_tty}").Output()
	f := strings.Fields(string(b))
	if err != nil || len(f) != 2 {
		return nil, errors.New("pane unavailable")
	}
	return detectPaneAgent(f[0], f[1])
}
