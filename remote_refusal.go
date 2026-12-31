package main

import (
	"errors"
	"sync"
	"time"
)

// A refusal has two texts. The phone is sent the rule only: no engine, conversation id, title,
// folder or count, and the same words for a pane that does not exist as for one that is off, so
// a phone cannot map what is on the computer by walking pane ids. The detail, with ids, is
// written to remote/session.log on the computer, where the person can read it.
type remoteRefusal struct {
	phone, detail string
	temporary     bool
}

func (e remoteRefusal) Error() string   { return e.phone }
func (e remoteRefusal) Temporary() bool { return e.temporary }

// remoteRefuse builds a refusal: what was refused, which rule refused it and the command that
// shows the rule.
func remoteRefuse(action, rule, detail string) error {
	return remoteRefusal{phone: action + " refused: " + rule + "; inspect with ptln remote access", detail: action + ": " + detail}
}

const remoteRuleOff = "phone access is off for this session"

var remoteRefusalLog = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// remoteLogRefusal records the detail of a refusal that is being sent to a phone, once a minute
// for the same phone and cause. It returns err so a caller can log and send in one expression.
func remoteLogRefusal(route string, err error) error {
	var r remoteRefusal
	if !errors.As(err, &r) || r.detail == "" || r.temporary {
		return err
	}
	now := time.Now()
	remoteRefusalLog.Lock()
	key := relayDir() + "\x00" + route + "\x00" + r.detail
	last, seen := remoteRefusalLog.at[key]
	if len(remoteRefusalLog.at) > 512 {
		remoteRefusalLog.at = map[string]time.Time{}
	}
	remoteRefusalLog.at[key] = now
	remoteRefusalLog.Unlock()
	if !seen || now.Sub(last) > time.Minute {
		remoteSessionLog(route, errors.New("refused: "+r.detail))
	}
	return err
}
