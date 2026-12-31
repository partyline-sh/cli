package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"syscall"
)

// Bump when parsing changes which rows a file yields: indexes from the old parser then
// name different turns, so phones must treat the result as a new conversation.
const transcriptParserVersion = "2"

// Below the channel's 48 KiB transcript cap, leaving room for the envelope fields.
const transcriptIndexLimit = 46 * 1024

type indexedEntry struct {
	Index int `json:"index"`
	transcriptEntry
}

// transcriptView is what an indexed phone receives, on the topic and from a page request.
type transcriptView struct {
	Conversation string         `json:"conversation"`
	Epoch        string         `json:"epoch"`
	Version      uint64         `json:"version"`
	BaseVersion  *uint64        `json:"baseVersion,omitempty"`
	Total        int            `json:"total"`
	Mode         string         `json:"mode,omitempty"`
	Entries      []indexedEntry `json:"entries"`
	Target       string         `json:"target,omitempty"`
}

// transcriptState is a copy of a cursor taken under the cache lock.
type transcriptState struct {
	conversation, epoch string
	version             uint64
	total, dropped      int
	entries             []transcriptEntry
	vers                []uint64
	offsets             []int64
	end                 int64
	path, engine        string
	// older reads turns [start, before) for a store that is not a file of lines.
	older func(start, before int) ([]transcriptEntry, error)
}

// transcriptEpoch names the versioning scheme. Versions are file offsets, which survive a host
// restart and a cache eviction, so a phone's saved cursor still gets a delta. Change this only
// if versions stop being offsets.
func transcriptEpoch() string { return "offsets-1" }

// A conversation is one session file's contents as one parser version reads them. Session
// files only grow, so the first line identifies the contents: a file replaced under the same
// path (new inode) or truncated and rewritten in place starts differently, which makes it a new
// conversation, and old indexes never leak into it. A host restart reads the same first line.
// settled is false until that line is complete, so the name is computed again later.
func transcriptConversation(path string, info os.FileInfo, f io.ReaderAt) (name string, head []byte, settled bool) {
	inode := uint64(0)
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = uint64(st.Ino)
	}
	head = make([]byte, 64*1024)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	line := bytes.IndexByte(head, '\n')
	if line >= 0 {
		head = head[:line]
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", path, inode, transcriptParserVersion, head)))
	return hex.EncodeToString(sum[:8]), head, line >= 0 || n == 64*1024
}

// rewritten reports whether the file no longer starts with the line the cursor was built on:
// a truncate-and-rewrite in place keeps the inode and may even grow the file.
func (c *transcriptCursor) rewritten(f io.ReaderAt) bool {
	if !c.settled {
		return false
	}
	b := make([]byte, len(c.head))
	n, _ := f.ReadAt(b, 0)
	return n != len(b) || !bytes.Equal(b, c.head)
}

func transcriptSum(e transcriptEntry) uint64 {
	b, _ := json.Marshal(e)
	h := fnv.New64a()
	h.Write(b)
	return h.Sum64()
}

// reversion gives each turn in the window a version: kept from the previous parse when the
// turn is unchanged, otherwise the next counter value. Edits to earlier turns (a tool result
// arriving late) therefore show up in a delta, not only new turns.
// reversion gives each turn the offset of the line that last changed it, plus one, and the view
// the offset read so far. A phone holding version V needs exactly the turns changed by lines
// starting at or after V.
func (c *transcriptCursor) reversion(oldDropped int, oldVers, oldSums []uint64) {
	vers := make([]uint64, len(c.entries))
	sums := make([]uint64, len(c.entries))
	for i, e := range c.entries {
		sums[i] = transcriptSum(e)
		vers[i] = uint64(e.at) + 1
	}
	c.vers, c.sums = vers, sums
	c.version = uint64(c.offset)
}

func loadTranscriptState(path, engine string) (*transcriptState, error) {
	transcriptCache.Lock()
	defer transcriptCache.Unlock()
	c, err := loadTranscriptCursor(path, engine)
	if err != nil {
		return nil, err
	}
	s := &transcriptState{
		conversation: c.conversation, epoch: c.epoch, version: c.version,
		total: c.count, dropped: c.count - len(c.entries), vers: append([]uint64(nil), c.vers...),
		// Offsets are append-only and never rewritten, so a capped view is safe to share.
		offsets: c.offsets[:len(c.offsets):len(c.offsets)], end: c.offset, path: path, engine: engine,
	}
	s.entries = make([]transcriptEntry, len(c.entries))
	for i, e := range c.entries {
		e.Tools = append([]transcriptTool{}, e.Tools...)
		s.entries[i] = e
	}
	return s, nil
}

func entrySize(e indexedEntry) int {
	b, _ := json.Marshal(e)
	return len(b) + 1
}

// tail is the newest contiguous turns that fit.
func (s *transcriptState) tail() []indexedEntry {
	out := []indexedEntry{}
	size := 0
	for i := len(s.entries) - 1; i >= 0; i-- {
		e := indexedEntry{Index: s.dropped + i, transcriptEntry: s.entries[i]}
		if size += entrySize(e); size > transcriptIndexLimit {
			break
		}
		out = append([]indexedEntry{e}, out...)
	}
	return out
}

// changed is every turn edited after version, or ok=false when they do not fit.
func (s *transcriptState) changed(version uint64) (out []indexedEntry, ok bool) {
	out = []indexedEntry{}
	size := 0
	for i, v := range s.vers {
		if v <= version {
			continue
		}
		e := indexedEntry{Index: s.dropped + i, transcriptEntry: s.entries[i]}
		if size += entrySize(e); size > transcriptIndexLimit {
			return nil, false
		}
		out = append(out, e)
	}
	return out, true
}

// transcriptPeerCursor is what one phone last received for one pane.
type transcriptPeerCursor struct {
	Conversation string `json:"conversation"`
	Epoch        string `json:"epoch"`
	Version      uint64 `json:"version"`
}

// view answers the topic for an indexed phone and advances its cursor to what it was sent.
func (s *transcriptState) view(cursor *transcriptPeerCursor) transcriptView {
	v := transcriptView{Conversation: s.conversation, Epoch: s.epoch, Version: s.version, Total: s.total, Mode: "tail"}
	if cursor.Conversation == s.conversation && cursor.Epoch == s.epoch && cursor.Version <= s.version {
		if entries, ok := s.changed(cursor.Version); ok {
			base := cursor.Version
			v.Mode, v.Entries, v.BaseVersion = "delta", entries, &base
		}
	}
	if v.Mode == "tail" {
		v.Entries = s.tail()
	}
	*cursor = transcriptPeerCursor{Conversation: s.conversation, Epoch: s.epoch, Version: s.version}
	return v
}

var errTranscriptConversation = errors.New("conversation changed")

// page returns the contiguous turns that end just before index before. Turns still in memory
// come from the window; older ones are read from their recorded file offsets, so a page costs
// only its own bytes however long the session is.
func (s *transcriptState) page(before int) ([]indexedEntry, error) {
	if before > s.total {
		before = s.total
	}
	if before <= 0 {
		return []indexedEntry{}, nil
	}
	start := max(0, before-64)
	var rows []transcriptEntry
	if start >= s.dropped {
		rows = s.entries[start-s.dropped : before-s.dropped]
	} else {
		var err error
		if rows, err = s.read(start, before); err != nil {
			return nil, err
		}
	}
	out := []indexedEntry{}
	size := 0
	for i := len(rows) - 1; i >= 0; i-- {
		e := indexedEntry{Index: start + i, transcriptEntry: rows[i]}
		if size += entrySize(e); size > transcriptIndexLimit && len(out) > 0 {
			break
		}
		out = append([]indexedEntry{e}, out...)
	}
	return out, nil
}

// read parses turns [start, before) from the file. It reads a few turns past before so a tool
// result written just after its call still marks that call finished.
func (s *transcriptState) read(start, before int) ([]transcriptEntry, error) {
	if s.older != nil {
		return s.older(start, before)
	}
	if start < 0 || before > len(s.offsets) || start >= before {
		return nil, errors.New("unavailable")
	}
	end := s.end
	if before+16 < len(s.offsets) {
		end = s.offsets[before+16]
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err = f.Seek(s.offsets[start], io.SeekStart); err != nil {
		return nil, err
	}
	rows, _, err := parseTranscriptWith(io.LimitReader(f, end-s.offsets[start]), s.engine, nil, transcriptParse{limit: before - start + 16})
	if err != nil {
		return nil, err
	}
	if len(rows) < before-start {
		return nil, errors.New("unavailable")
	}
	return rows[:before-start], nil
}
