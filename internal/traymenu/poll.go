package traymenu

import "time"

// Poller decides, on each check, where the tray's state comes from. The watcher writes the state
// to ~/.partyline/state.json every few seconds; the tray reads it only when it was rewritten. With
// no snapshot, or one gone stale (no watcher), it runs `ptln state`, which works the state out
// itself and costs a second or more: no more often than every CLIEvery.
type Poller struct {
	read    time.Time // the snapshot's modification time when last read
	lastCLI time.Time
}

// Choice is what a check does.
type Choice int

const (
	Wait Choice = iota
	ReadFile
	RunCLI
)

const (
	CheckEvery = 2 * time.Second  // how often the tray looks at the snapshot's modification time
	CLIEvery   = 30 * time.Second // how often, at most, it runs `ptln state` itself
	Stale      = 30 * time.Second // a snapshot older than this means no watcher writes it
)

// Next is the choice at now, for a snapshot written at mtime (exists false: none).
func (p *Poller) Next(now, mtime time.Time, exists bool) Choice {
	if exists && now.Sub(mtime) <= Stale {
		if mtime.Equal(p.read) {
			return Wait
		}
		p.read = mtime
		return ReadFile
	}
	if !p.lastCLI.IsZero() && now.Sub(p.lastCLI) < CLIEvery {
		return Wait
	}
	p.lastCLI = now
	return RunCLI
}
