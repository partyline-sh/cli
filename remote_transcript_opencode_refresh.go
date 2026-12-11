package main

import "errors"

// opencodeRefresh reads what changed since the cursor was last brought up to date. It asks for
// the rows from the window's first turn on, without their bodies, and reads again only the rows
// that are new, whose stamp moved, or that could still be changing: the newest two, and any row
// stamped in the last millisecond seen, which may have been written again within it.
//
// errOpencodeMoved means the turns no longer line up with the indexes phones hold: a row went
// away, appeared before the end, or stopped having anything to show. The caller starts afresh.
// On any other error the cursor is as it was.
func (c *transcriptCursor) opencodeRefresh(stat [2]ocFileStamp) error {
	oc := c.oc
	gens, err := opencodeGens(oc.path)
	if err != nil {
		return err
	}
	var from *ocRow
	if len(oc.tail) > 0 {
		from = &oc.tail[0]
	}
	rows, before, err := opencodeRows(oc.path, oc.session, gens, from, false)
	if err != nil {
		return err
	}
	if before != oc.before || len(rows) < len(oc.tail) {
		return errOpencodeMoved
	}
	var load []ocRow
	read := map[string]bool{}
	for i, r := range rows {
		if i < len(oc.tail) {
			old := oc.tail[i]
			if old.gen != r.gen || old.id != r.id {
				return errOpencodeMoved
			}
			if old.stamp == r.stamp && old.parts == r.parts && r.stamp < oc.mark && i < len(rows)-2 {
				rows[i].shown = old.shown
				continue
			}
		}
		load, read[r.id] = append(load, r), true
	}
	entries, err := opencodeEntries(oc.path, oc.session, gens, load)
	if err != nil {
		return err
	}
	// The j-th row with something to show is the window's j-th turn: the tail starts there.
	j, next, changed := 0, c.version+1, false
	for i, r := range rows {
		was := i < len(oc.tail) && oc.tail[i].shown
		if !read[r.id] {
			if was {
				j++
			}
			continue
		}
		e, ok := entries[r.id]
		rows[i].shown = ok
		switch {
		case was && !ok:
			return errOpencodeMoved
		case was:
			if sum := transcriptSum(e); sum != c.sums[j] {
				c.entries[j], c.sums[j], c.vers[j], changed = e, sum, next, true
			}
			j++
		case ok:
			// A turn can only be added after every turn already numbered.
			if j != len(c.entries) {
				return errOpencodeMoved
			}
			c.entries, c.sums, c.vers = append(c.entries, e), append(c.sums, transcriptSum(e)), append(c.vers, next)
			oc.shown = append(oc.shown, r)
			c.count++
			j, changed = j+1, true
		}
		if r.stamp > oc.mark {
			oc.mark = r.stamp
		}
	}
	if changed {
		c.version = next
	}
	if drop := len(c.entries) - 200; drop > 0 {
		c.entries, c.sums, c.vers = c.entries[drop:], c.sums[drop:], c.vers[drop:]
	}
	oc.tail, oc.stat = rows, stat
	oc.keep(c)
	return nil
}

// opencodeState is the copy of the cursor a phone is answered from, as loadTranscriptState makes
// for a file. Its older turns are read from the store by id.
func (c *transcriptCursor) opencodeState() *transcriptState {
	oc := c.oc
	s := &transcriptState{
		conversation: c.conversation, epoch: c.epoch, version: c.version, total: c.count, dropped: c.count - len(c.entries),
		vers: append([]uint64(nil), c.vers...), path: oc.path, engine: "opencode",
	}
	s.entries = make([]transcriptEntry, len(c.entries))
	for i, e := range c.entries {
		e.Tools = append([]transcriptTool{}, e.Tools...)
		s.entries[i] = e
	}
	// Rows are only appended, so a capped view is safe to share.
	path, session, shown := oc.path, oc.session, oc.shown[:len(oc.shown):len(oc.shown)]
	s.older = func(start, before int) ([]transcriptEntry, error) {
		if start < 0 || before > len(shown) || start >= before {
			return nil, errors.New("unavailable")
		}
		gens, err := opencodeGens(path)
		if err != nil {
			return nil, err
		}
		entries, err := opencodeEntries(path, session, gens, shown[start:before])
		if err != nil {
			return nil, err
		}
		out := make([]transcriptEntry, 0, before-start)
		for _, r := range shown[start:before] {
			e, ok := entries[r.id]
			if !ok {
				return nil, errors.New("unavailable")
			}
			out = append(out, e)
		}
		return out, nil
	}
	return s
}
