package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"time"
)

// An opencode session's conversation, indexed the way remote_transcript_index.go indexes a
// session file: the same cursor, the same window of the last 200 turns, the same tail, delta
// and page answers. What differs is where turns come from and what a version is.
//
// A file only grows, so its versions are offsets. A database row is rewritten in place while
// an answer streams, so here a version is a counter: a turn gets the next value whenever what a
// phone would be sent for it changes.
//
// The store is read again only when its files changed, and then only from the window's first
// row on. A row removed or added before the end (opencode's undo) moves every later index, so
// the session is then read afresh.
//
// Counters and indexes are only known to hold while this cursor lives: rows can move while
// nothing is watching. So every fresh read is a new conversation, named at random, and a phone
// drops what it held and takes the tail again: after an undo, after this process restarts, and
// after the cursor was evicted. Within one cursor a phone gets deltas as for a file.

type opencodeCursor struct {
	path, session string
	stat          [2]ocFileStamp // the database and its write-ahead log when last read
	shown         []ocRow        // the row behind every turn, oldest first; only appended to
	tail          []ocRow        // every row from the window's first turn on
	before        int            // rows older than tail[0]
	mark          int64          // newest stamp read
	reason        string         // why there is no conversation
	retry         time.Time
}

type ocFileStamp struct {
	size int64
	mod  time.Time
}

var errOpencodeMoved = errors.New("opencode rows moved")

// opencodeEpoch names the versioning scheme, as transcriptEpoch does for files.
const opencodeEpoch = "counter-1"

// opencodeRetry spaces out reads of a store that could not be read. opencodeSettle is how long
// a store must have been still before unchanged files are taken to mean unchanged rows.
var opencodeRetry = 2 * time.Second

const opencodeSettle = 2 * time.Second

func opencodeRandom() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func opencodeStat(path string) (stat [2]ocFileStamp, err error) {
	for i, name := range []string{path, path + "-wal"} {
		info, e := os.Stat(name)
		if e != nil {
			if i == 0 {
				return stat, e
			}
			continue
		}
		stat[i] = ocFileStamp{info.Size(), info.ModTime()}
	}
	return stat, nil
}

// opencodeTranscriptState is loadTranscriptState for one opencode session. A store that is
// missing, locked or not understood gives no state and the reason, never an error: the person
// sees a session with no conversation yet.
func opencodeTranscriptState(path, session string) (*transcriptState, string) {
	transcriptCache.Lock()
	defer transcriptCache.Unlock()
	key := path + "\x00" + session
	stat, err := opencodeStat(path)
	if err != nil {
		delete(transcriptCache.files, key)
		return nil, "no opencode store"
	}
	c := transcriptCache.files[key]
	now := time.Now()
	// A store written in the last moments is read whatever its files say: two writes can share
	// one timestamp and leave the size as it was. After a failure it is left alone for a moment;
	// the turns already held are still right.
	settled := now.Sub(stat[0].mod) > opencodeSettle && now.Sub(stat[1].mod) > opencodeSettle
	if c != nil && c.oc.reason == "" && (c.oc.stat != stat || !settled) && !now.Before(c.oc.retry) {
		if err = c.opencodeRefresh(stat); errors.Is(err, errOpencodeMoved) {
			c = nil
		} else if err != nil {
			c.oc.retry = now.Add(opencodeRetry)
		}
	}
	if c != nil && c.oc.reason != "" && !now.Before(c.oc.retry) {
		c = nil
	}
	if c == nil {
		if c, err = opencodeBuild(path, session, stat); err != nil {
			reason := "opencode store could not be read"
			if errors.Is(err, errOpencodeMoved) {
				reason = "opencode store changed while it was read"
			}
			c = &transcriptCursor{oc: &opencodeCursor{reason: reason, retry: now.Add(opencodeRetry)}}
		}
	}
	c.used = now
	opencodeCache(key, c)
	if c.oc.reason != "" {
		return nil, c.oc.reason
	}
	return c.opencodeState(), ""
}

// opencodeCache stores a cursor beside the session files' cursors, under the same bound.
func opencodeCache(key string, c *transcriptCursor) {
	if len(transcriptCache.files) >= 8 && transcriptCache.files[key] == nil {
		var oldest string
		for k, other := range transcriptCache.files {
			if oldest == "" || other.used.Before(transcriptCache.files[oldest].used) {
				oldest = k
			}
		}
		delete(transcriptCache.files, oldest)
	}
	transcriptCache.files[key] = c
}

// opencodeBuild reads a session from the start: every row's id, and the last 200 turns.
func opencodeBuild(path, session string, stat [2]ocFileStamp) (*transcriptCursor, error) {
	gens, err := opencodeGens(path)
	if err != nil {
		return nil, err
	}
	rows, _, err := opencodeRows(path, session, gens, nil, true)
	if err != nil {
		return nil, err
	}
	oc := &opencodeCursor{path: path, session: session, stat: stat}
	c := &transcriptCursor{epoch: opencodeEpoch, conversation: opencodeRandom(), version: 1, oc: oc}
	for _, r := range rows {
		if r.stamp > oc.mark {
			oc.mark = r.stamp
		}
		if r.shown {
			oc.shown = append(oc.shown, r)
		}
	}
	c.count = len(oc.shown)
	window := oc.shown[max(0, c.count-200):]
	entries, err := opencodeEntries(path, session, gens, window)
	if err != nil {
		return nil, err
	}
	for _, r := range window {
		e, ok := entries[r.id]
		if !ok {
			return nil, errOpencodeMoved
		}
		c.entries, c.vers, c.sums = append(c.entries, e), append(c.vers, 1), append(c.sums, transcriptSum(e))
	}
	oc.tail = rows
	oc.keep(c)
	return c, nil
}

// keep cuts the tail down to the rows from the window's first turn on.
func (oc *opencodeCursor) keep(c *transcriptCursor) {
	if len(c.entries) == 0 {
		return
	}
	first := oc.shown[c.count-len(c.entries)]
	for i, r := range oc.tail {
		if r.gen == first.gen && r.id == first.id {
			oc.before, oc.tail = oc.before+i, oc.tail[i:]
			return
		}
	}
}
