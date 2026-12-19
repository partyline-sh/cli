package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"
)

// The window a card is open in: the macOS viewer (ptln-show --card) or the local page server and
// the default browser. Both load the same host document and report the same events.

// cardEvent is one line from the host page. It crossed from the page, so every field is checked
// before it is used.
type cardEvent struct {
	Event        string      `json:"event"`
	Rev          int         `json:"rev"`
	Action       string      `json:"action,omitempty"`
	Answers      cardStrings `json:"answers,omitempty"`
	Unresponsive bool        `json:"unresponsive,omitempty"`
	Path         string      `json:"path,omitempty"`
	Error        string      `json:"error,omitempty"`
}

// cardStrings is a map of strings that refuses anything else: encoding/json would read null as "".
type cardStrings map[string]string

func (m *cardStrings) UnmarshalJSON(b []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("answers must be an object")
	}
	out := make(cardStrings, len(raw))
	for name, v := range raw {
		text, ok := v.(string)
		if !ok {
			return errors.New("answers must be strings")
		}
		out[name] = text
	}
	*m = out
	return nil
}

const cardEventLimit = 1 << 20

func cardEventFrom(line []byte) (cardEvent, bool) {
	var e cardEvent
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if len(line) > cardEventLimit || dec.Decode(&e) != nil {
		return e, false
	}
	switch e.Event {
	case "ready", "closed", "result", "kept", "screenshot":
	default:
		return e, false
	}
	answers, err := cardAnswers(e.Answers)
	if err != nil {
		return e, false
	}
	e.Answers = answers
	return e, true
}

// cardWindow is an open window: its events, and the end of it.
type cardWindow struct {
	display string
	events  chan cardEvent
	gone    chan struct{} // closed when the window or its server is gone
	close   func()
	// The viewer is told when the card was replaced: snapshot asks its page for the answers as
	// they stand (a kept event), load shows the next version. The served page polls and does both
	// by itself, so these are nil there.
	snapshot func()
	load     func() error
	shoot    func(*shotJob) // ask the viewer for a screenshot of what it shows once that is ready
}

// How long the viewer's page has to report its answers before the next version is loaded anyway.
var cardKeepWait = 2500 * time.Millisecond

// cardPanel shows the session's card and stays until the window is gone. It is offerPanel's
// branch for a card, so it runs once the person is at the asking pane.
func cardPanel(ctx context.Context, pane string, owner panelOwner, p panelPresentation) (string, bool, error) {
	s := p.Card
	life, stop := context.WithCancel(ctx)
	defer stop()
	// The version the window shows. Read before the window opens: a card replaced in between is
	// then loaded twice, never missed.
	_, _, shown := s.current()
	w, err := cardWindowFor(life, s)
	if err != nil {
		return "", true, err
	}
	defer w.close()
	result := cardResult{Display: w.display}
	tick := time.NewTicker(panelPoll)
	defer tick.Stop()
	var keepBy <-chan time.Time
	shoot := func() {
		if job := s.wantShot(); job != nil {
			if w.shoot == nil {
				job.finish(shotUnavailable)
				return
			}
			w.shoot(job)
		}
	}
	next := func() error {
		keepBy = nil
		_, _, rev := s.current()
		shown = rev
		err := w.load()
		shoot()
		return err
	}
	shoot()
	for {
		select {
		case <-life.Done():
			return "", true, life.Err()
		case <-tick.C:
			if current, e := cardOwner(pane); e != nil || current != owner {
				s.end()
				result.Status = "cancelled"
				return result.text(), true, nil
			}
		case <-w.gone:
			s.end()
			result.Status = "closed"
			return result.text(), true, nil
		case <-s.changed:
			if w.snapshot != nil {
				w.snapshot()
				keepBy = time.After(cardKeepWait)
			}
		case <-keepBy:
			if err := next(); err != nil {
				return "", true, err
			}
		case e := <-w.events:
			switch e.Event {
			case "screenshot":
				s.shotTaken(e)
			case "kept":
				// The answers of the version the window shows, reported before it is replaced.
				if keepBy != nil && e.Rev == shown {
					s.keep(e.Answers)
					if err := next(); err != nil {
						return "", true, err
					}
				}
			case "closed":
				if s.settle(e) {
					result.Status = "closed"
					return result.text(), true, nil
				}
			case "result":
				// Only an action this card offers, for the card as it now stands, counts: the
				// page is not taken at its word.
				if !s.settle(e) {
					continue
				}
				result.Action, result.Answers = e.Action, e.Answers
				if e.Unresponsive {
					result.Detail = "The card did not answer when asked for its fields, so only the action is known."
				}
				return result.text(), true, nil
			}
		}
	}
}

// cardWindowFor opens the window this machine has. A variable so a test can stand in for it.
var cardWindowFor = func(ctx context.Context, s *cardSession) (*cardWindow, error) {
	switch cardDisplay() {
	case "viewer":
		return cardViewer(ctx, s)
	case "browser":
		return cardServed(ctx, s)
	}
	return nil, errors.New("no window can be opened here")
}
