package main

import (
	"bufio"
	"io"
)

// Only an oversized record's first 64 KiB survives a tick or restart. The
// remaining bytes are discarded in reader-sized chunks until a newline arrives.
type mailboxLongLine struct {
	Start  int64
	Size   int64
	Prefix []byte
}

type mailboxLines struct {
	r                *bufio.Reader
	skip             *mailboxLongLine
	line             []byte
	start, end, size int64
	large            bool
	err              error
}

func newMailboxLines(r io.Reader, offset int64, skip *mailboxLongLine) *mailboxLines {
	if skip != nil {
		copy := *skip
		skip = &copy
	}
	return &mailboxLines{r: bufio.NewReaderSize(r, 64*1024), end: offset, skip: skip}
}

func (l *mailboxLines) next() bool {
	l.start, l.large = l.end, false
	var b []byte
	var size int64
	if l.skip != nil {
		l.start, size = l.skip.Start, l.skip.Size
	}
	for {
		chunk, err := l.r.ReadSlice('\n')
		size += int64(len(chunk))
		if l.skip == nil {
			if size > transcriptLineLimit {
				prefix := append([]byte(nil), b[:min(len(b), 64*1024)]...)
				if len(prefix) < 64*1024 {
					prefix = append(prefix, chunk[:min(len(chunk), 64*1024-len(prefix))]...)
				}
				l.skip = &mailboxLongLine{Start: l.start, Prefix: prefix}
				b = nil
			} else {
				b = append(b, chunk...)
			}
		}
		if l.skip != nil {
			l.skip.Size = size
			l.end = l.start + size
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if err != io.EOF {
				l.err = err
			}
			return false
		}
		l.end, l.size = l.start+size, size-1
		if l.skip != nil {
			l.line, l.large, l.skip = l.skip.Prefix, true, nil
		} else {
			l.line = b[:len(b)-1]
		}
		return true
	}
}
