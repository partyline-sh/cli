package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

const jobsStateBytes = 2 * 1024 * 1024

func (r *localJobsRunner) stateDir(id string) string {
	key := filepath.Base(filepath.Dir(r.store.Dir(id, "unused")))
	return filepath.Join(r.base(), "state", key)
}

// State operations share a lock distinct from the run lock. Human edits can happen
// during engine execution; promotion only renames the agent directory.
func (r *localJobsRunner) withState(id string, log io.Writer, fn func(string) error) error {
	dir := r.stateDir(id)
	return withJobsFileLock(dir+".lock", func() error {
		if err := os.MkdirAll(filepath.Join(dir, "current"), 0700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return err
		}
		agent := filepath.Join(dir, "current", "agent")
		if _, err := os.Lstat(agent); errors.Is(err, os.ErrNotExist) {
			restored := false
			for _, name := range []string{"next-agent", "previous-agent"} {
				src := filepath.Join(dir, name)
				if err := jobsCopyState(src, "", false); err != nil {
					continue
				}
				if err := os.Rename(src, agent); err != nil {
					return err
				}
				fmt.Fprintf(log, "state: recovered agent from %s\n", name)
				restored = true
				break
			}
			if !restored {
				// Existing but invalid generations must not silently become empty state.
				for _, name := range []string{"next-agent", "previous-agent"} {
					if _, e := os.Lstat(filepath.Join(dir, name)); e == nil {
						return errors.New("no valid agent state generation to recover")
					}
				}
				if err := os.Mkdir(agent, 0700); err != nil {
					return err
				}
			}
		} else if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(dir, "current", "human"), 0700); err != nil {
			return err
		}
		return fn(dir)
	})
}

// Open every component without following links, including during concurrent
// replacement by an unsandboxed engine. Copy through descriptors and bound actual
// bytes read, rather than trusting metadata supplied by the agent.
func jobsCopyState(src, dst string, output bool) error {
	fd, err := unix.Open(src, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	root := os.NewFile(uintptr(fd), src)
	defer root.Close()
	files, remaining := 0, int64(jobsStateBytes)
	var walk func(*os.File, string, int) error
	walk = func(dir *os.File, target string, depth int) error {
		entries, err := dir.ReadDir(-1)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !utf8.ValidString(name) || strings.Contains(name, "..") {
				return fmt.Errorf("invalid state name %q", name)
			}
			if output && depth == 0 && name == "human" {
				return errors.New("human is reserved for person-owned state")
			}
			childFD, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				return fmt.Errorf("state %s: %w", name, err)
			}
			child := os.NewFile(uintptr(childFD), name)
			err = func() error {
				defer child.Close()
				info, err := child.Stat()
				if err != nil {
					return err
				}
				next := ""
				if target != "" {
					next = filepath.Join(target, name)
				}
				if info.IsDir() {
					if depth >= 1 {
						return errors.New("state exceeds 2 levels deep")
					}
					if next != "" {
						if err := os.Mkdir(next, 0700); err != nil {
							return err
						}
					}
					return walk(child, next, depth+1)
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("state %s is not a regular file", name)
				}
				files++
				if files > 50 {
					return errors.New("state exceeds 50 files")
				}
				var writer io.Writer = io.Discard
				var dest *os.File
				if next != "" {
					dest, err = os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if err != nil {
						return err
					}
					defer dest.Close()
					writer = dest
				}
				n, err := io.Copy(writer, io.LimitReader(child, remaining+1))
				remaining -= n
				if err != nil {
					return err
				}
				if remaining < 0 {
					return errors.New("state exceeds 2 MiB")
				}
				if dest != nil {
					return dest.Close()
				}
				return nil
			}()
			if err != nil {
				return err
			}
		}
		return nil
	}
	if dst != "" {
		if err := os.Mkdir(dst, 0700); err != nil {
			return err
		}
	}
	return walk(root, dst, 0)
}

func (r *localJobsRunner) prepareState(id, worktree string, log io.Writer) error {
	return r.withState(id, log, func(dir string) error {
		input := filepath.Join(worktree, ".job-state")
		// A tracked path must never redirect supervisor writes through a symlink.
		if err := os.RemoveAll(input); err != nil {
			return err
		}
		if err := os.Mkdir(input, 0700); err != nil {
			return err
		}
		for _, owner := range []string{"agent", "human"} {
			if err := jobsCopyState(filepath.Join(dir, "current", owner), filepath.Join(input, owner), false); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *localJobsRunner) applyState(run jobs.Run, log io.Writer) string {
	if run.State != jobs.Succeeded || run.Result == nil {
		return "unchanged"
	}
	source := filepath.Join(run.ResultDir, "state")
	if _, err := os.Lstat(source); errors.Is(err, os.ErrNotExist) {
		return "unchanged"
	}
	err := r.withState(run.JobID, log, func(dir string) error {
		next := filepath.Join(dir, "next-agent")
		if err := os.RemoveAll(next); err != nil {
			return err
		}
		if err := jobsCopyState(source, next, true); err != nil {
			_ = os.RemoveAll(next)
			return err
		}
		if err := jobsCopyState(next, "", false); err != nil {
			return err
		}
		previous := filepath.Join(dir, "previous-agent")
		if err := os.RemoveAll(previous); err != nil {
			return err
		}
		agent := filepath.Join(dir, "current", "agent")
		if err := os.Rename(agent, previous); err != nil {
			return err
		}
		return os.Rename(next, agent)
	})
	if err != nil {
		return "rejected: " + err.Error()
	}
	return "updated"
}
