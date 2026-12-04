package main

import "time"

// Keep known files collecting every tick; enumerate new sessions once a minute.
// This cache belongs to the watcher, so it cannot cross homes or watcher runs.
type mailboxSourceSchedule struct {
	next  time.Time
	known []mailboxSource
}

func (s *mailboxSourceSchedule) sources(now time.Time) []mailboxSource {
	return s.load(now, discoverMailboxSources)
}

func (s *mailboxSourceSchedule) load(now time.Time, discover func(time.Time) []mailboxSource) []mailboxSource {
	if s.next.IsZero() || !now.Before(s.next) {
		s.known = discover(now)
		s.next = now.Add(time.Minute)
	}
	return s.known
}
