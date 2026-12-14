package main

import (
	"fmt"
	"os"
	"sync"
	"syscall"
)

// An engine's SQLite store is read again only when it changed. Its signature is what a write
// changes: the file and its write-ahead log, each by inode, size and mtime, and the headers SQLite
// rewrites on a commit (the database's change counter, the log's salts and checkpoint number).
// mtimes alone are not enough: a disk with whole-second mtimes (HFS+) gives two writes in the same
// second the same mtime, and a page rewritten in place leaves the size as it was.

// sqliteStoreSig is path's signature, "" when the store is not there.
func sqliteStoreSig(path string) string {
	db := fileSig(path, 24, 4)
	if db == "" {
		return ""
	}
	return db + "|" + fileSig(path+"-wal", 0, 32)
}

// fileSig is a file's inode, size and mtime and n bytes of its header from off, "" when it is not
// there.
func fileSig(path string, off int64, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = uint64(st.Ino)
	}
	head := make([]byte, n)
	k, _ := f.ReadAt(head, off)
	return fmt.Sprintf("%d:%d:%d:%x", ino, fi.Size(), fi.ModTime().UnixNano(), head[:k])
}

// storeListCache keeps the sessions last listed from each store with the signature they were read
// at.
type storeListCache struct {
	mu    sync.Mutex
	by    map[string]storeListEntry
	reads int // how many times a store was read; for tests
}

type storeListEntry struct {
	sig  string
	list []aiSession
}

var opencodeListCache = &storeListCache{}

// get is the store's sessions: the last list while the store is unchanged, read now otherwise.
func (c *storeListCache) get(path string, read func() []aiSession) []aiSession {
	sig := sqliteStoreSig(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.by[path]; ok && sig != "" && e.sig == sig {
		return append([]aiSession(nil), e.list...)
	}
	if sig == "" {
		delete(c.by, path)
		return nil
	}
	list := read()
	c.reads++
	if c.by == nil {
		c.by = map[string]storeListEntry{}
	}
	c.by[path] = storeListEntry{sig: sig, list: list}
	return append([]aiSession(nil), list...)
}
