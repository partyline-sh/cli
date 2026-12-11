package main

import (
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Reading claude's and codex's history files into the index, each from where the last read
// stopped. The parser is the one the phone's transcript uses (parseTranscriptWith), so what
// counts as a person's text is decided in one place.

// searchChunk is how much of a file one parse is given. A line longer than that is given more.
const searchChunk = 4 << 20

// searchFiles is every session file there is a reader for, most recently written first, so a
// run that is out of time has covered the recent ones. A subagent's file is not a conversation
// a person had and is left out.
func searchFiles() []usageFile {
	var out []usageFile
	for _, f := range usageHistoryFiles() {
		if f.engine == "claude" && filepath.Base(filepath.Dir(f.path)) == "subagents" {
			continue
		}
		out = append(out, f)
	}
	return out
}

// searchLimited hands a parse at most left bytes, and nothing more once stop says so.
type searchLimited struct {
	r               io.Reader
	left            int64
	stop            func() bool
	capped, stopped bool
}

func (l *searchLimited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		l.capped = true
		return 0, io.EOF
	}
	if l.stop() {
		l.stopped = true
		return 0, io.EOF
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

// searchFileMeta reads the session's id, folder and title the way the session list does.
func searchFileMeta(f usageFile) (session, folder, title string) {
	if f.engine == "claude" {
		folder, title = scanClaude(f.path)
		return strings.TrimSuffix(filepath.Base(f.path), ".jsonl"), folder, title
	}
	return scanCodex(f.path)
}

// searchSourceForFile finds or makes the file's source and says whether what was read from it
// still stands: a file that shrank, is another file under the same name, or no longer holds
// what was read is started over.
func searchSourceForFile(sources map[string]*searchSource, f usageFile) (src *searchSource, restart bool) {
	dev, ino := usageFileIdentity(f.info)
	src = sources[f.path]
	if src == nil {
		src = &searchSource{path: f.path, engine: f.engine, home: f.home, changed: true}
		sources[f.path] = src
	} else if src.readTo > 0 && (f.info.Size() < src.readTo || dev != src.dev || ino != src.ino || searchRewritten(f, src)) {
		restart = true
	}
	src.seen = true
	src.dev, src.ino = dev, ino
	return src, restart
}

func searchRewritten(f usageFile, src *searchSource) bool {
	if src.before == "" || (f.info.Size() == src.size && f.info.ModTime().UnixNano() == src.mtime) {
		return false
	}
	file, err := os.Open(f.path)
	if err != nil {
		return false
	}
	defer file.Close()
	return usageBefore(file, src.readTo) != src.before
}

// searchAdvanceFile brings one file's source up to date and reports whether it is now settled.
// Each chunk's rows and the new position are committed together, so a run that stops, or is
// killed, loses nothing and reads nothing twice. Every folder a chunk names is asked about
// before any of the chunk's rows are kept: the first one inside a boundary ends the reading
// and removes what was read.
func searchAdvanceFile(db *sql.DB, f usageFile, src *searchSource, restart bool, mem *searchMembership, stop func() bool) (bool, error) {
	size, mtime := f.info.Size(), f.info.ModTime().UnixNano()
	session, folder, title := searchFileMeta(f)
	if session == "" {
		return true, nil // not a session yet: codex has not written its first line
	}
	if restart {
		src.folders = nil
	}
	src.sawFolder(folder)
	src.session, src.folder = session, folder
	// leave ends the reading in state: nothing of the session is kept, and it is not read
	// again until it changes or its folders' membership does.
	leave := func(state int) (bool, error) {
		return true, searchInTx(db, func(tx *sql.Tx) error {
			if err := src.forget(tx); err != nil {
				return err
			}
			src.state, src.size, src.mtime, src.settled = state, size, mtime, true
			return src.save(tx)
		})
	}
	state := mem.of(src)
	switch {
	case state == searchUnknown:
		return false, nil // its folders are asked about on a later run; nothing is read before
	case state != searchIndexed:
		return leave(state)
	case restart || src.state != searchIndexed:
		if err := searchInTx(db, func(tx *sql.Tx) error {
			if err := src.forget(tx); err != nil {
				return err
			}
			src.state = searchIndexed
			return src.save(tx)
		}); err != nil {
			return false, err
		}
	}
	src.title = searchTitle(title)
	file, err := os.Open(f.path)
	if err != nil {
		return false, nil // unreadable now: tried again on the next run
	}
	defer file.Close()
	limit := int64(searchChunk)
	for {
		if _, err := file.Seek(src.readTo, io.SeekStart); err != nil {
			return false, nil
		}
		lim := &searchLimited{r: io.LimitReader(file, size-src.readTo), left: limit, stop: stop}
		moved := false
		entries, consumed, err := parseTranscriptWith(lim, f.engine, nil, transcriptParse{limit: 1 << 30, safe: true,
			cwd: func(dir string) { moved = src.sawFolder(dir) || moved }})
		if err != nil {
			return false, nil
		}
		if lim.capped && consumed == 0 {
			limit *= 4 // one line is longer than the chunk
			continue
		}
		limit = searchChunk
		if moved {
			switch state := mem.of(src); {
			case state == searchUnknown:
				// Not kept, not skipped: the chunk is read again once the folder is answered.
				return false, searchInTx(db, func(tx *sql.Tx) error { return src.save(tx) })
			case state != searchIndexed:
				return leave(state)
			}
		}
		done := !lim.capped && !lim.stopped // the end of the file, or a last line still being written
		var rows []searchRow
		for _, e := range entries {
			rows = append(rows, searchRows(f.engine, e)...)
		}
		src.readTo += consumed
		src.before, src.size, src.mtime, src.settled = usageBefore(file, src.readTo), size, mtime, done
		if err := searchInTx(db, func(tx *sql.Tx) error {
			if err := src.save(tx); err != nil {
				return err
			}
			return searchInsert(tx, src.id, rows, time.Unix(0, mtime))
		}); err != nil {
			return false, err
		}
		if done || lim.stopped {
			return done, nil
		}
	}
}
