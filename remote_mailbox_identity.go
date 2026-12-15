package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"syscall"
)

// Mailbox positions describe source bytes, independently of UI parser versions.
func mailboxSourceIdentity(path string, info os.FileInfo, f io.ReaderAt) (string, []byte, bool) {
	inode := uint64(0)
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = uint64(st.Ino)
	}
	head := make([]byte, 64*1024)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	line := bytes.IndexByte(head, '\n')
	if line >= 0 {
		head = head[:line]
	}
	return mailboxDigest([]byte(fmt.Sprintf("%s\x00%d\x00%s", path, inode, head))), head, line >= 0
}

type mailboxReadCounter struct {
	r io.Reader
	n int64
}

func (r *mailboxReadCounter) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	r.n += int64(n)
	return n, err
}

func mailboxFileIdentity(info os.FileInfo) string {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
	}
	return ""
}
