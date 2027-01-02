package main

import (
	"bytes"
	"encoding/json"
	"os"
	"sync"
	"syscall"
	"time"
)

// When a history was last written to by its session, from the history itself.
//
// A file's mtime is not that time. Resuming a Claude Code session (`claude --resume`) rewrites the
// records of every subagent the session ever ran and sets their histories' mtime to the moment of
// the resume, so anything that reads "written lately" off the mtime sees every finished subagent
// as working again. Claude Code and Codex stamp each record they write with its time, so the
// newest stamped record is read instead: the mtime only says when a file may have changed, and
// a file whose mtime is old needs no read at all.

const historyLastTail = 64 << 10 // bytes read from the end; one record is far smaller

// lastRecord is the newest stamped record of a history: when it was written, and whether it is a
// Claude assistant message that ended its turn (end_turn / stop_sequence), which for a subagent
// is its last word. ok=false when no record in the tail carries a time.
type lastRecord struct {
	at    time.Time
	final bool
	ok    bool
}

type lastRecordRead struct {
	size int64
	mod  time.Time
	ino  uint64
	rec  lastRecord
}

var lastRecordCache = struct {
	sync.Mutex
	files map[string]lastRecordRead
}{files: map[string]lastRecordRead{}}

// historyLastRecord reads path's newest stamped record. A file is read again only when its size,
// mtime or inode changed.
func historyLastRecord(path string) lastRecord {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return lastRecord{}
	}
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = uint64(st.Ino)
	}
	lastRecordCache.Lock()
	held, ok := lastRecordCache.files[path]
	lastRecordCache.Unlock()
	if ok && held.size == fi.Size() && held.mod.Equal(fi.ModTime()) && held.ino == ino {
		return held.rec
	}
	read := lastRecordRead{size: fi.Size(), mod: fi.ModTime(), ino: ino}
	if buf := historyTail(path, fi.Size(), historyLastTail); buf != nil {
		read.rec = parseLastRecord(buf)
	}
	lastRecordCache.Lock()
	if len(lastRecordCache.files) > 2048 {
		lastRecordCache.files = map[string]lastRecordRead{}
	}
	lastRecordCache.files[path] = read
	lastRecordCache.Unlock()
	return read.rec
}

// parseLastRecord is the last complete line of buf that carries a timestamp.
func parseLastRecord(buf []byte) lastRecord {
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
		buf = buf[:i] // a line with no newline yet is still being written
	} else {
		return lastRecord{}
	}
	for len(buf) > 0 {
		line := buf
		if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
			line, buf = buf[i+1:], buf[:i]
		} else {
			buf = nil
		}
		var rec struct {
			Timestamp string `json:"timestamp"`
			Type      string `json:"type"`
			Message   struct {
				StopReason string `json:"stop_reason"`
			} `json:"message"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &rec) != nil || rec.Timestamp == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
		if err != nil {
			continue
		}
		final := rec.Type == "assistant" && (rec.Message.StopReason == "end_turn" || rec.Message.StopReason == "stop_sequence")
		return lastRecord{at: at, final: final, ok: true}
	}
	return lastRecord{}
}

// historyWrittenAt is when the session last wrote to its history: the newest stamped record, or
// the file's mtime when no record carries a time. mod is that mtime.
func historyWrittenAt(path string, mod time.Time) time.Time {
	if rec := historyLastRecord(path); rec.ok && rec.at.Before(mod) {
		return rec.at
	}
	return mod
}
