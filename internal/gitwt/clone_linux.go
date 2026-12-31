package gitwt

import (
	"context"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// cloneFile makes dst a copy-on-write clone of the plain file src (a FICLONE reflink: btrfs,
// xfs, bcachefs). It fails, and leaves nothing, when dst exists or the file system cannot
// clone; it never copies.
func cloneFile(src, dst string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	err = unix.IoctlFileClone(int(out.Fd()), int(in.Fd()))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// cloneTree clones a whole folder, file by file.
func cloneTree(ctx context.Context, src, dst string) error { return cloneTreeWalk(ctx, src, dst) }

// statOf is what an index entry records of a file, as git reads it from lstat.
func statOf(fi os.FileInfo) (fileStat, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileStat{}, false
	}
	return fileStat{
		ctimeSec: uint32(st.Ctim.Sec), ctimeNsec: uint32(st.Ctim.Nsec),
		mtimeSec: uint32(st.Mtim.Sec), mtimeNsec: uint32(st.Mtim.Nsec),
		dev: uint32(st.Dev), ino: uint32(st.Ino), uid: st.Uid, gid: st.Gid, size: uint32(st.Size),
	}, true
}
