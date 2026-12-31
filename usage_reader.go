package main

import (
	"bufio"
	"io"
)

// usageLineCap is the longest history line that is parsed. A longer one (a pasted image, a large
// file written by a tool) is skipped and counted, never loaded.
var usageLineCap = 4 << 20

// usageLines streams r and calls line for each complete line no longer than usageLineCap. It
// returns how many bytes of complete lines it consumed, so a half-written last line is left for
// the next read, and how many lines it skipped for length. stop is asked between lines; when it
// says yes the read ends early with done false.
func usageLines(r io.Reader, stop func() bool, line func([]byte)) (read int64, skipped int, done bool, err error) {
	br := bufio.NewReaderSize(r, 256<<10)
	var long []byte // a line longer than the reader's buffer, so far
	var pending int64
	over := false
	for n := 0; ; n++ {
		if n&0xff == 0xff && pending == 0 && stop != nil && stop() {
			return read, skipped, false, nil
		}
		chunk, err := br.ReadSlice('\n')
		pending += int64(len(chunk))
		switch err {
		case bufio.ErrBufferFull:
			if !over && len(long)+len(chunk) <= usageLineCap {
				long = append(long, chunk...)
			} else {
				over, long = true, long[:0]
			}
			continue
		case nil:
		case io.EOF:
			return read, skipped, true, nil // what is pending has no newline yet
		default:
			return read, skipped, false, err
		}
		switch {
		case over || len(long)+len(chunk) > usageLineCap+1:
			skipped++
		case len(long) > 0:
			long = append(long, chunk...)
			line(long[:len(long)-1])
		default:
			line(chunk[:len(chunk)-1])
		}
		read, pending, over, long = read+pending, 0, false, long[:0]
	}
}
