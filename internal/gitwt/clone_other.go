//go:build !darwin && !linux

package gitwt

import (
	"context"
	"errors"
	"os"
)

var errNoClone = errors.New("this system has no copy-on-write clone")

func cloneFile(src, dst string) error { return errNoClone }

func cloneTree(ctx context.Context, src, dst string) error { return errNoClone }

func statOf(fi os.FileInfo) (fileStat, bool) { return fileStat{}, false }
