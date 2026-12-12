package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"partyline.sh/partyline/internal/remote"
)

// Every command in the phone protocol has an explicit rule. Unknown commands fail closed.
func remoteRequestAccess(m remote.Message) error {
	switch m.Type {
	case "push_info", "push_set", "delivery_set", "delivery_mute":
		return nil // pairing/delivery configuration contains no session text
	case "session_list":
		return nil // list filters before search, counts and pagination
	case "session_open":
		var req struct {
			Engine string `json:"engine"`
			Key    string `json:"key"`
		}
		b, _ := json.Marshal(m.Data)
		_ = json.Unmarshal(b, &req)
		return remoteRequire(remoteConversationID(req.Engine, req.Key), m.Type)
	case "chat_send", "chat_limit", "chat_cursor":
		return remoteRequire("chat", m.Type)
	case "loop_detail", "loop_prepare", "loop_action":
		return remoteRequire("loops", m.Type)
	case "jobs_detail":
		return remoteRequire("jobs", m.Type)
	case "shell_open":
		return remoteRequire("terminal:new", m.Type+" host shell creation")
	case "term_list":
		return nil // result rows are filtered
	case "term_open":
		var req struct {
			Session string `json:"session"`
		}
		b, _ := json.Marshal(m.Data)
		if json.Unmarshal(b, &req) != nil {
			return remoteRefuse(m.Type, "invalid session rule", "invalid session rule")
		}
		if req.Session == "" {
			return remoteRequire("phone:new", m.Type+" host shell creation")
		}
		return remoteRequire("phone:"+req.Session, m.Type)
	case "term_input", "term_ack", "term_resize", "term_detach", "term_close":
		return remoteRequire("phone:"+m.Pane, m.Type)
	case "input", "input_submit", "session_close", "terminal_close", "terminal_history", "resize", "live_open", "live_input", "live_close", "live_ping", "transcript_cursor", "transcript_page", "upload_begin", "upload_chunk", "upload_finish", "upload_cancel":
		if m.Pane == "" && strings.HasPrefix(m.Type, "upload_") {
			return remoteLegacyUploadAccess(m.Type)
		}
		if err := remotePaneAccess(m.Pane); err != nil {
			return fmt.Errorf("%s: %w", m.Type, err)
		}
		return nil
	}
	return remoteRefuse("request "+strconv.Quote(m.Type), "no phone access rule", "no phone access rule")
}
func remoteAccessResult(route string, m remote.Message, err error) remote.Message {
	remoteLogRefusal(route, err)
	kind := "input_result"
	if strings.HasPrefix(m.Type, "live_") {
		kind = "live_result"
	}
	if strings.HasPrefix(m.Type, "term_") {
		kind = "term_result"
	}
	return remote.Message{Type: kind, ID: m.ID, Pane: m.Pane, Status: "refused", Reason: err.Error()}
}

// Keep only identity metadata beside cached results, never input text or upload bytes.
func remoteAccessRuleMessage(m remote.Message) remote.Message {
	r := remote.Message{Type: m.Type, Pane: m.Pane}
	if m.Type == "session_open" {
		r.Data = m.Data
		return r
	}
	// Successful effects can remove the pane. Cache its stable id, not the pane
	// number which may later belong to another conversation.
	switch m.Type {
	case "input", "input_submit", "session_close", "terminal_close", "terminal_history", "resize", "upload_begin", "upload_chunk", "upload_finish", "upload_cancel":
		for _, row := range remotePaneInventory(m.Pane) {
			if row["pane"] != m.Pane || row["session"] == contractorSession() {
				continue
			}
			return remoteStableRule(m, remoteRowID(row))
		}
	}
	return r
}

func remoteRequestBinding(m remote.Message) string {
	// Payloads are deliberately omitted except session identity metadata.
	r := remote.Message{Type: m.Type, Pane: m.Pane, Target: m.Target}
	if m.Type == "session_open" || m.Type == "session_close" {
		r.Data = m.Data
	}
	b, _ := json.Marshal(r)
	return string(b)
}

func remoteStableRule(m remote.Message, id string) remote.Message {
	engine, key, ok := strings.Cut(id, ":")
	if ok {
		return remote.Message{Type: "session_open", Data: map[string]string{"engine": engine, "key": key}}
	}
	return remote.Message{Type: m.Type, Pane: m.Pane}
}

// Resolve the authorization row once and retain only its stable rule for retries.
func remoteRequestAccessAndRule(m remote.Message) (remote.Message, error) {
	if strings.HasPrefix(m.Type, "upload_") {
		if m.Pane == "" {
			return remote.Message{Type: m.Type}, remoteLegacyUploadAccess(m.Type)
		}
		if id, _, direct, err := remoteDirectUploadIdentity(m.Pane); direct {
			if err != nil {
				err = fmt.Errorf("%s: %w", m.Type, err) // the same words as every other pane refusal
			}
			return remoteStableRule(m, id), err
		}
	}
	switch m.Type {
	case "input", "input_submit", "session_close", "terminal_close", "terminal_history", "resize", "upload_begin", "upload_chunk", "upload_finish", "upload_cancel":
		for _, row := range remotePaneInventory(m.Pane) {
			if row["pane"] != m.Pane {
				continue
			}
			rule := remote.Message{Type: m.Type, Pane: m.Pane}
			if row["session"] != contractorSession() {
				rule = remoteStableRule(m, remoteRowID(row))
			}
			if err := remoteRowAccess(row); err != nil {
				return rule, fmt.Errorf("%s: %w", m.Type, err)
			}
			return rule, nil
		}
	}
	return remoteAccessRuleMessage(m), remoteRequestAccess(m)
}
