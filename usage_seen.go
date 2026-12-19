package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// A Claude request id is counted once per file, however far apart its lines are and however many
// reads lie between them. For that each Claude history file has a set of the requests already
// counted, kept beside the index as 8-byte hashes: the ids themselves are not stored anywhere.
//
// The set is bounded: it holds the first usageSeenMax requests of a file (2 MiB). Past that, a
// request is remembered for the read it is in and for the next few requests after it
// (usageRecentKept), which covers how engines actually write a request, a few lines apart; a
// request first seen past the bound and written again in a LATER read, further apart than that,
// is counted again.
//
// The file is appended to and the index holds how many hashes are committed, as with the rows
// file: hashes written by a run that died before saving the index are not read.

// usageSeenMax is how many requests a file's set holds.
var usageSeenMax = 1 << 18

// usageRequestHash names a request without keeping its id.
func usageRequestHash(id string) uint64 {
	sum := sha256.Sum256([]byte(id))
	return binary.LittleEndian.Uint64(sum[:8])
}

func usageSeenPath(src *usageSource) string {
	return filepath.Join(usageDir(), "seen", fmt.Sprintf("%d-%d.bin", src.ID, src.Gen))
}

// usageSeenLoad reads the source's committed set.
func usageSeenLoad(src *usageSource) map[uint64]struct{} {
	set := map[uint64]struct{}{}
	if src.Seen == 0 {
		return set
	}
	f, err := os.Open(usageSeenPath(src))
	if err != nil {
		return set
	}
	defer f.Close()
	buf := make([]byte, 8*src.Seen)
	n, _ := io.ReadFull(f, buf)
	for i := 0; i+8 <= n; i += 8 {
		set[binary.LittleEndian.Uint64(buf[i:])] = struct{}{}
	}
	return set
}

// usageSeenAppend adds hashes after the committed ones, up to the bound, and counts them in the
// source. On an error nothing is counted: those requests are then remembered only as recent ones.
func usageSeenAppend(src *usageSource, hashes []uint64) {
	if room := usageSeenMax - src.Seen; len(hashes) > room {
		hashes = hashes[:max(0, room)]
	}
	if len(hashes) == 0 {
		return
	}
	path := usageSeenPath(src)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	buf := make([]byte, 8*len(hashes))
	for i, h := range hashes {
		binary.LittleEndian.PutUint64(buf[8*i:], h)
	}
	_, err = f.WriteAt(buf, int64(8*src.Seen))
	if cerr := f.Close(); err == nil && cerr == nil {
		src.Seen += len(hashes)
	}
}

// usageSeenDrop removes the set of a source that is about to be read again from the start.
func usageSeenDrop(src *usageSource) { _ = os.Remove(usageSeenPath(src)) }
