package gitwt

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The new worktree's index, written here so that git does not read every cloned file again.
//
// An index entry holds a file's object id and what lstat said of the file when git last knew it
// to be that object; while lstat still says the same, git takes the file as unchanged without
// reading it. `git read-tree` leaves those fields empty, and filling them through git means git
// reading and hashing each file, one at a time, which costs as much as the checkout this
// replaces. So each cloned file is hashed here, several at once (blobID), and only a file whose
// content is the commit's object gets its lstat written into the entry. Every other entry is
// written as read-tree would write it, empty, and `git reset --hard` then writes that file.
//
// The format is index version 2 (gitformat-index): a header, the entries sorted by path, a
// checksum. No extension is written; git adds its own on its next write.

// fileStat is the part of lstat an index entry records.
type fileStat struct {
	ctimeSec, ctimeNsec, mtimeSec, mtimeNsec uint32
	dev, ino, uid, gid, size                 uint32
}

// newHash is the hash the repository names objects with, told by an object id's length.
func newHash(oid string) hash.Hash {
	if len(oid) == 64 {
		return sha256.New()
	}
	return sha1.New()
}

// blobID is the id git gives a blob of size bytes read from r.
func blobID(oid string, size int64, r io.Reader) (string, error) {
	h := newHash(oid)
	fmt.Fprintf(h, "blob %d\x00", size)
	if n, err := io.Copy(h, r); err != nil || n != size {
		return "", fmt.Errorf("read %d of %d bytes: %v", n, size, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// verified reports whether the file or link at path is the object oid, with its lstat taken
// before it was read: a later write changes what lstat says, and git then reads the file.
func verified(path, oid string, link bool) (fileStat, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return fileStat{}, false
	}
	var got string
	if link {
		to, err := os.Readlink(path)
		if err != nil {
			return fileStat{}, false
		}
		got, err = blobID(oid, int64(len(to)), strings.NewReader(to))
		if err != nil {
			return fileStat{}, false
		}
	} else {
		f, err := os.Open(path)
		if err != nil {
			return fileStat{}, false
		}
		got, err = blobID(oid, fi.Size(), f)
		f.Close()
		if err != nil {
			return fileStat{}, false
		}
	}
	st, ok := statOf(fi)
	return st, ok && got == oid
}

// writeIndex writes the index of the worktree at dst: every file of tree, with the lstat of
// the ones in clean. It replaces nothing: the worktree was made with --no-checkout and has no
// index yet.
func writeIndex(dst string, tree map[string]treeEntry, clean map[string]fileStat) error {
	admin, err := adminDir(dst)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(tree))
	for name := range tree {
		names = append(names, name)
	}
	slices.Sort(names) // git orders entries by the bytes of the path
	var b bytes.Buffer
	b.WriteString("DIRC")
	put := func(v ...uint32) {
		for _, x := range v {
			_ = binary.Write(&b, binary.BigEndian, x)
		}
	}
	put(2, uint32(len(names)))
	for _, name := range names {
		e := tree[name]
		mode, err := strconv.ParseUint(e.mode, 8, 32)
		if err != nil {
			return err
		}
		oid, err := hex.DecodeString(e.oid)
		if err != nil {
			return err
		}
		st := clean[name] // the zero value where the file is not known to be this object
		start := b.Len()
		put(st.ctimeSec, st.ctimeNsec, st.mtimeSec, st.mtimeNsec, st.dev, st.ino, uint32(mode), st.uid, st.gid, st.size)
		b.Write(oid)
		_ = binary.Write(&b, binary.BigEndian, uint16(min(len(name), 0xfff)))
		b.WriteString(name)
		// One to eight NULs: the entry ends on a multiple of eight bytes.
		size := b.Len() - start
		b.Write(make([]byte, (size+8)&^7-size))
	}
	sum := newHash(tree[names[0]].oid)
	sum.Write(b.Bytes())
	b.Write(sum.Sum(nil))
	tmp := filepath.Join(admin, "index.ptln-new")
	if err := os.WriteFile(tmp, b.Bytes(), 0o644); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(admin, "index")); err == nil {
		os.Remove(tmp)
		return fmt.Errorf("%s already has an index", dst)
	}
	return os.Rename(tmp, filepath.Join(admin, "index"))
}

// adminDir is the git directory of the linked worktree at dst, read from the .git file git
// wrote there.
func adminDir(dst string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dst, ".git"))
	if err != nil {
		return "", err
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok || dir == "" {
		return "", fmt.Errorf("%s/.git does not name a git directory", dst)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(dst, dir)
	}
	return dir, nil
}
