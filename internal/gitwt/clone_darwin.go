package gitwt

import (
	"context"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// cloneFile makes dst a copy-on-write clone of the plain file src (APFS clonefile). It fails,
// and leaves nothing, when dst exists or the file system cannot clone; it never copies.
func cloneFile(src, dst string) error {
	return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)
}

// cloneTree clones a whole folder. clonefile takes a folder and clones everything under it in
// one call, which is many times faster than a call per file; where it will not, file by file.
func cloneTree(ctx context.Context, src, dst string) error {
	if unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW) == nil {
		return nil
	}
	return cloneTreeWalk(ctx, src, dst)
}

// statOf is what an index entry records of a file, as git reads it from lstat.
func statOf(fi os.FileInfo) (fileStat, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileStat{}, false
	}
	return fileStat{
		ctimeSec: uint32(st.Ctimespec.Sec), ctimeNsec: uint32(st.Ctimespec.Nsec),
		mtimeSec: uint32(st.Mtimespec.Sec), mtimeNsec: uint32(st.Mtimespec.Nsec),
		dev: uint32(st.Dev), ino: uint32(st.Ino), uid: st.Uid, gid: st.Gid, size: uint32(st.Size),
	}, true
}
