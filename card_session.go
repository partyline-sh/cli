package main

import (
	"context"
	"sync"
)

// cardSession is one card while it is open. Sending a card with the same id again replaces the
// card in the same window and keeps the person's answers.
type cardSession struct {
	mu      sync.Mutex
	doc     *cardDoc
	rev     int               // counts the versions of this card; the page says which one it shows
	kept    map[string]string // the answers as they stood when the card was last replaced
	wait    chan cardOutcome  // whoever waits for the card's answer; nil for a note
	over    bool              // the window answered or is gone: nothing replaces this card now
	changed chan struct{}     // the card was replaced; the window has to catch up
	shot    *shotJob          // a screenshot wanted of the current version, not yet asked of the viewer
	asked   *shotJob          // the one the viewer was asked for
	cancel  context.CancelFunc
}

// wantShot hands the window the screenshot to ask the viewer for, once.
func (s *cardSession) wantShot() *shotJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shot == nil {
		return nil
	}
	s.asked.finish("The card was replaced before its screenshot was taken.")
	s.asked, s.shot = s.shot, nil
	return s.asked
}

// shotTaken is the viewer's report.
func (s *cardSession) shotTaken(e cardEvent) {
	s.mu.Lock()
	job := s.asked
	s.asked = nil
	s.mu.Unlock()
	job.taken(e)
}

// cardOutcome is how a card's window ended.
type cardOutcome struct {
	text string
	err  error
}

func (s *cardSession) current() (*cardDoc, map[string]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doc, s.kept, s.rev
}

// asks reports whether somebody is waiting for this card's answer.
func (s *cardSession) asks() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.doc.Actions) > 0
}

// settle ends the card with what the page reported, if it is about the card as it now stands:
// a press counts only for an action this version offers. After it nothing replaces the card.
func (s *cardSession) settle(e cardEvent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over || e.Rev != s.rev || (e.Event == "result" && !s.doc.action(e.Action)) {
		return false
	}
	s.over = true
	return true
}

// end marks the card as gone for any other reason.
func (s *cardSession) end() {
	s.mu.Lock()
	s.over = true
	s.mu.Unlock()
}

func (s *cardSession) finish(o cardOutcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.over = true
	s.shot.finish("The card's window closed before the screenshot was taken.")
	s.asked.finish("The card's window closed before the screenshot was taken.")
	if s.wait != nil {
		s.wait <- o
		s.wait = nil
	}
}

// replace puts a new version of the card in the open window. The call that waited for the old
// version is told it was replaced. It reports false when the window is already gone.
func (s *cardSession) replace(doc *cardDoc, shot *shotJob) (chan cardOutcome, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over {
		return nil, false
	}
	s.shot.finish("The card was replaced before its screenshot was taken.")
	s.shot = shot
	if s.wait != nil {
		s.wait <- cardOutcome{text: cardResult{Status: "replaced"}.text()}
		s.wait = nil
	}
	s.doc = doc
	s.rev++
	var wait chan cardOutcome
	if len(doc.Actions) > 0 {
		wait = make(chan cardOutcome, 1)
		s.wait = wait
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return wait, true
}

// keep records the answers the page reported before it loads the next version.
func (s *cardSession) keep(answers map[string]string) {
	s.mu.Lock()
	s.kept = answers
	s.mu.Unlock()
}
