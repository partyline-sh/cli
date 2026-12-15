package main

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

func remoteRequire(id, action string) error {
	s, err := loadSettings()
	if err != nil {
		return remoteRefusal{phone: action + " refused: phone access settings unavailable; inspect with ptln remote access", detail: action + ": " + err.Error(), temporary: true}
	}
	if id != "" && slices.Contains(s.RemoteIncluded, id) {
		return nil
	}
	switch id {
	case "chat", "loops", "jobs", "terminal:new", "phone:new": // the name of a switch is the rule
		return remoteRefuse(action, "phone access is off for "+id, "phone access is off for "+id)
	case "":
		return remoteRefuse(action, remoteRuleOff, "phone access is off: no stable id")
	}
	return remoteRefuse(action, remoteRuleOff, "phone access is off for "+id)
}
func remoteConversationID(engine, key string) string {
	if key == "" || strings.HasPrefix(key, "new-") {
		return ""
	}
	if strings.HasPrefix(key, "terminal:") && declaredShell(engine) {
		return key
	}
	if engine == "" || declaredShell(engine) {
		return ""
	}
	return engine + ":" + key
}

// A detected process must resolve to its own conversation, never inherit its shell's access.
func remoteRowID(row map[string]string) string {
	if row["detected"] == "true" {
		return row["detectedID"]
	}
	return remoteConversationID(row["engine"], row["key"])
}

// Each cause has its own rule text for the phone and its own detail for the computer's log.
func remoteRowEvidence(row map[string]string) error {
	action := "session " + row["pane"]
	if row["detectionUnavailable"] == "true" {
		return remoteRefusal{phone: action + " refused: its processes could not be inspected just now; inspect with ptln remote access", temporary: true}
	}
	if row["ambiguous"] == "true" {
		return remoteRefuse(action, "ambiguous shell", "ambiguous shell, more than one engine is in its foreground")
	}
	return nil
}

// remoteRowAccess is the whole decision for a pane: the access rule, then the data boundary
// (boundary_phone_read.go), asked on every read.
func remoteRowAccess(row map[string]string) error {
	if err := remoteRowIncluded(row); err != nil {
		return err
	}
	return remoteRowBoundary(row)
}

func remoteRowIncluded(row map[string]string) error {
	if err := remoteRowEvidence(row); err != nil {
		return err
	}
	action := "session " + row["pane"]
	if row["session"] == contractorSession() {
		c, err := remoteContractorForPane(row)
		if err != nil {
			return err
		}
		return remoteContractorAccess(c, action)
	}
	id := remoteRowID(row)
	switch {
	case id != "":
		return remoteRequire(id, action)
	case row["identityUnavailable"] == "true":
		// Exact process arguments are not readable on this system (remote_process_args_other.go).
		return remoteRefuse(action, "on this system Partyline cannot identify an engine it did not start; start the session with Partyline", row["engine"]+" was started by hand in this shell and its conversation cannot be identified here")
	case row["detected"] == "true":
		return remoteRefuse(action, "Partyline cannot identify the engine running in this shell; start the session with Partyline", row["engine"]+" in this shell shows no exact resume id in its arguments")
	case row["key"] != "":
		return remoteRefuse(action, "this session has no stable id yet", "key "+row["key"]+" is not a stable conversation id yet")
	}
	return remoteNoPaneRecord(row["pane"], "Partyline did not record this exact pane as a conversation, shell or contractor")
}

// Rule for every screen, history and live stream: Partyline must have recorded this exact pane
// as a conversation, a shell or a contractor when it created or adopted it. A window's options,
// its id, its title and a neighbouring pane never stand in for that record.
func remoteNoPaneRecord(pane, detail string) error {
	return remoteRefuse("session "+pane, "no pane record", "no pane record: "+detail)
}

func remotePaneAccess(pane string) error {
	_, err := remoteCaptureIdentity(pane)
	return err
}

func remoteTopicAccess(topic string) error {
	switch topic {
	case "sessions":
		return nil // each row is checked separately
	case "board", "gates", "contractors":
		return remoteRequire("loops", topic)
	case "chat", "jobs":
		return remoteRequire(topic, topic)
	}
	if strings.HasPrefix(topic, "transcript:") {
		return remotePaneAccess(strings.TrimPrefix(topic, "transcript:"))
	}
	if remoteSessionPane.MatchString(topic) {
		_, err := remoteScreenIdentity(topic)
		return err
	}
	return remoteRefuse("topic "+strconv.Quote(topic), "no phone access rule", "no phone access rule")
}

// Resolve from fresh process evidence; callers reading text compare both sides.
func remotePaneID(pane string) string {
	for _, row := range remotePaneInventory(pane) {
		if row["pane"] == pane && remoteRowEvidence(row) == nil {
			return remotePaneIDFromRow(row)
		}
	}
	return ""
}

type remoteCaptureRefusal struct{ error }

func (e remoteCaptureRefusal) Unwrap() error   { return e.error }
func (e remoteCaptureRefusal) Permanent() bool { return !remoteTemporary(e.error) }

func remoteCaptureIdentity(pane string) (string, error) {
	for _, row := range remotePaneInventory(pane) {
		if row["pane"] == pane {
			return remotePaneIDFromRow(row), remoteRowAccess(row)
		}
	}
	return "", remotePaneRefusal(pane)
}
func remotePaneIDFromRow(row map[string]string) string {
	if row["session"] == contractorSession() {
		c, err := remoteContractorForPane(row)
		if err != nil {
			return ""
		}
		return "contractor:" + c.ID + ":" + remoteContractorOwner(c)
	}
	return remoteRowID(row)
}
func remoteCaptureUnchanged(pane, id string) error {
	next, err := remoteScreenIdentity(pane)
	if err != nil {
		return remoteCaptureRefusal{err}
	}
	if id == "" || next != id {
		return remoteCaptureRefusal{remoteRefuse("session "+pane, "its identity changed during the read", "identity changed during capture")}
	}
	return nil
}
func remoteTemporary(err error) bool {
	var temporary interface{ Temporary() bool }
	return errors.As(err, &temporary) && temporary.Temporary()
}

func locateAuthorizedTranscript(agent *detectedAgent, cwd, pane string) *aiSession {
	id := detectedSessionID(agent)
	if id == "" {
		return nil
	}
	s := locateDetectedTranscript(agent, cwd, "")
	if s == nil || s.ID != id || s.Tool != agent.engine {
		return nil
	}
	return remoteTranscriptOutside(s)
}

func remotePaneExists(pane string) bool {
	for _, row := range remotePaneInventory(pane) {
		if row["pane"] == pane {
			return true
		}
	}
	return false
}

// A pane that does not exist reads, on the phone, exactly like one that is off.
func remotePaneRefusal(pane string) error {
	return remoteRefuse("session "+pane, remoteRuleOff, "no such pane in a Partyline session")
}
