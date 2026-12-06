package main

import (
	"io"
	"os"
	"sort"
	"syscall"
)

// The history files a reader exists for, and reading one from where the last read stopped.

type usageFile struct {
	path, home, engine string
	info               os.FileInfo
}

// usageHistoryFiles is every history file a reader exists for, most recently written first, so a
// read that runs out of time has covered the recent days.
func usageHistoryFiles() []usageFile {
	var out []usageFile
	for _, root := range loadSessionRoots() {
		for engine, files := range map[string][]string{"claude": claudeUsageFiles(root.Home), "codex": codexUsageFiles(root.Home)} {
			for _, p := range files {
				if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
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

// usageReadFrom is called with the path and offset of each read.
var usageReadFrom = func(path string, offset int64) {}

// usageReadSource reads path from the source's offset to its last complete line.
func usageReadSource(path string, src *usageSource, stop func() bool) []usageRow {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(src.Offset, io.SeekStart); err != nil {
		return nil
	}
	usageReadFrom(path, src.Offset)
	saved := *src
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
		*src = saved // the next run reads it again
		return nil
	}
	reader.finish()
	src.Offset += read
	src.Skipped += skipped
	src.tail = done
	return acc.rows(src)
}
