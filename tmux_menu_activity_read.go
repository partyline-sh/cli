package main

import (
	"bytes"
	"io"
	"os"
	"sync"
	"time"
)

// Reading a session's activity must not be felt in the menu: only the end of the history is read
// (menuActivityTail), and a file whose size and time are what they were is not read again.

const menuActivityTail = 256 << 10

type activityRead struct {
	size int64
	mod  time.Time
	act  sessionActivity
	ok   bool
}

var menuActivityCache = struct {
	sync.Mutex
	files map[string]activityRead
}{files: map[string]activityRead{}}

// menuActivity is what s's history says of its current turn; ok=false when it says nothing: an
// engine with no reader here, a file that cannot be read, or a tail with no turn in it.
func menuActivity(s aiSession) (sessionActivity, bool) {
	switch s.Tool {
	case "claude", "codex":
	case "opencode":
		return opencodeActivity(s)
	default:
		return sessionActivity{}, false
	}
	fi, err := os.Stat(s.storePath)
	if err != nil {
		return sessionActivity{}, false
	}
	menuActivityCache.Lock()
	held, ok := menuActivityCache.files[s.storePath]
	menuActivityCache.Unlock()
	if ok && held.size == fi.Size() && held.mod.Equal(fi.ModTime()) {
		return held.act, held.ok
	}
	read := activityRead{size: fi.Size(), mod: fi.ModTime()}
	if buf := historyTail(s.storePath, fi.Size(), menuActivityTail); buf != nil {
		read.act, read.ok = parseActivity(buf, s.Tool, fi.Size() > int64(len(buf)))
	}
	menuActivityCache.Lock()
	if len(menuActivityCache.files) > 256 { // a menu left open for days does not keep every file it saw
		menuActivityCache.files = map[string]activityRead{}
	}
	menuActivityCache.files[s.storePath] = read
	menuActivityCache.Unlock()
	return read.act, read.ok
}

// historyTail is the last n bytes of a file of lines, from the start of a line.
func historyTail(path string, size, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	start := max64(size-n, 0)
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return nil
	}
	if start > 0 { // the first line is cut; drop it
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return nil
		}
		buf = buf[i+1:]
	}
	return buf
}

// parseActivity is the current turn in buf, the end of a claude or codex history. cut says the
// history is longer than buf.
func parseActivity(buf []byte, tool string, cut bool) (sessionActivity, bool) {
	entries, _, err := parseTranscriptWith(bytes.NewReader(buf), tool, nil, transcriptParse{limit: 400})
	if err != nil {
		return sessionActivity{}, false
	}
	a, start := turnActivity(entries)
	a.more = a.more && cut
	if tool == "codex" {
		codexTurnExtras(buf, start, &a)
	} else {
		claudeTurnExtras(buf, start, &a)
	}
	return a, len(entries) > 0 || a.tools > 0 || len(a.background) > 0
}

// historyLines calls fn with each complete line of buf and the offset it starts at.
func historyLines(buf []byte, fn func(line []byte, at int64)) {
	var at int64
	for len(buf) > 0 {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return // a line still being written
		}
		fn(buf[:i], at)
		at += int64(i) + 1
		buf = buf[i+1:]
	}
}
