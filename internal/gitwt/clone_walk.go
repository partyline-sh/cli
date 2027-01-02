package gitwt

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// cloneTreeWalk clones the folder src to dst file by file, with a bounded number at once: each
// plain file is cloned (never copied), each symbolic link is made again with the same target,
// each folder made with the source's permissions; sockets, pipes and devices are left out. It
// stops at the first file that cannot be cloned and returns why; the caller removes dst.
func cloneTreeWalk(ctx context.Context, src, dst string) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	type file struct {
		from, to string
		perm     os.FileMode
	}
	work := make(chan file)
	var wg sync.WaitGroup
	for range cloneWorkers() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range work {
				if ctx.Err() != nil {
					continue
				}
				if err := cloneFile(f.from, f.to); err != nil {
					stop(err)
				} else if err := os.Chmod(f.to, f.perm); err != nil {
					stop(err)
				}
			}
		}()
	}
	type folder struct {
		path string
		perm os.FileMode
	}
	var folders []folder
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			// Writable while it is filled; its own permissions go on afterwards.
			folders = append(folders, folder{to, fi.Mode().Perm()})
			return os.Mkdir(to, 0o700)
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case fi.Mode().IsRegular():
			select {
			case work <- file{p, to, fi.Mode().Perm()}:
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		}
		return nil
	})
	close(work)
	wg.Wait()
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		err = cause
	}
	if err != nil {
		return err
	}
	for i := len(folders) - 1; i >= 0; i-- {
		if err := os.Chmod(folders[i].path, folders[i].perm); err != nil {
			return err
		}
	}
	return nil
}
