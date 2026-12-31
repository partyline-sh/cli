package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

// The history files a reader exists for, and reading one from where the last read stopped.

type usageFile struct {
	path, home, engine string
	info               os.FileInfo
}

// usageWalk lists the regular files under root that keep says are history files. root may itself
// be a symbolic link (a history folder kept on another disk) and is resolved first; no link below
// it is followed, so a link inside cannot lead the reader anywhere else.
func usageWalk(root string, keep func(rel string) bool) []string {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil // WalkDir does not descend into a linked folder
		}
		if rel, err := filepath.Rel(resolved, p); err == nil && keep(rel) {
			out = append(out, filepath.Join(root, rel)) // named as the person knows it
		}
		return nil
	})
	return out
}

// usageHistoryFiles is every history file a reader exists for, most recently written first, so a
// read that runs out of time has covered the recent days.
func usageHistoryFiles() []usageFile {
	var out []usageFile
	for _, root := range loadSessionRoots() {
		for engine, files := range map[string][]string{"claude": claudeUsageFiles(root.Home), "codex": codexUsageFiles(root.Home)} {
			for _, p := range files {
				if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
					out = append(out, usageFile{p, root.Home, engine, info})
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].info.ModTime().Equal(out[j].info.ModTime()) {
			return out[i].info.ModTime().After(out[j].info.ModTime())
		}
		return out[i].path < out[j].path
	})
	return out
}

func usageFileIdentity(info os.FileInfo) (dev, ino uint64) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), uint64(st.Ino) // Dev is int32 on macOS
	}
	return 0, 0
}

// usageOpen opens a history file. A variable so a test can make one unreadable even as root.
var usageOpenFile = os.Open

// usageReadFrom is called with the path and offset of each read.
var usageReadFrom = func(path string, offset int64) {}

// usageBeforeWindow is how many bytes before the offset are remembered, as a hash, to notice a file
// that was rewritten in place: same file, no shorter, different content.
const usageBeforeWindow = 4096

// usageBefore is the hash of the bytes of f just before offset.
func usageBefore(f io.ReaderAt, offset int64) string {
	start := max64(0, offset-usageBeforeWindow)
	buf := make([]byte, offset-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:12])
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// usageSourceFor finds or makes the source of a history file, starting it over when the file is no
// longer the one that was read: it shrank, it is another file under the same name, or what was
// read is not what is there now. Its old rows are then replaced.
func usageSourceFor(ix *usageIndex, f usageFile) *usageSource {
	src := ix.Sources[f.path]
	dev, ino := usageFileIdentity(f.info)
	size, mtime := f.info.Size(), f.info.ModTime().UnixNano()
	switch {
	case src == nil:
		ix.Next++
		src = &usageSource{ID: ix.Next, Gen: 1}
		ix.Sources[f.path] = src
	case size < src.Offset || dev != src.Dev || ino != src.Ino || usageRewritten(f.path, src, size, mtime):
		usageSeenDrop(src)
		*src = usageSource{ID: src.ID, Gen: src.Gen + 1}
	}
	src.Home, src.Engine, src.Dev, src.Ino, src.Size, src.ModTime = f.home, f.engine, dev, ino, size, mtime
	return src
}

// usageRewritten checks the bytes before the offset, only when the file changed since it was read.
func usageRewritten(path string, src *usageSource, size, mtime int64) bool {
	if src.Offset == 0 || src.Before == "" || (size == src.Size && mtime == src.ModTime) {
		return false
	}
	f, err := usageOpenFile(path)
	if err != nil {
		return false // unreadable is reported by the read
	}
	defer f.Close()
	return usageBefore(f, src.Offset) != src.Before
}

// usageReadSource reads path from the source's offset to its last complete line. A file that
// cannot be read is marked with the reason and left as it was.
func usageReadSource(path string, src *usageSource, stop func() bool) []usageRow {
	saved := *src
	fail := func(err error) []usageRow {
		*src = saved
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		src.Unreadable = err.Error()
		return nil
	}
	f, err := usageOpenFile(path)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	if _, err := f.Seek(src.Offset, io.SeekStart); err != nil {
		return fail(err)
	}
	usageReadFrom(path, src.Offset)
	acc := &usageAcc{}
	var reader interface {
		line([]byte)
		finish()
	}
	if src.Engine == "claude" {
		reader = newClaudeUsageReader(path, src, acc)
	} else {
		reader = newCodexUsageReader(path, src, acc)
	}
	read, skipped, done, err := usageLines(io.LimitReader(f, src.Size-src.Offset), stop, reader.line)
	if err != nil {
		return fail(err)
	}
	reader.finish()
	src.Offset += read
	src.Skipped += skipped
	src.Before, src.Unreadable = usageBefore(f, src.Offset), ""
	src.tail = done
	return acc.rows(src)
}
