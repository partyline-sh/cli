package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func (c *jobsCLI) state(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ptln jobs state <job> [--path | --add <name> <file> [--append]]")
	}
	row, err := c.find(args[0])
	if err != nil {
		return err
	}
	if !row.Def.Job.State {
		return errors.New("job has not enabled state")
	}
	r, ok := c.actions.Runner().(*localJobsRunner)
	if !ok {
		return errors.New("state unsupported by runner")
	}
	var name, source string
	pathOnly, appendFile := false, false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--path":
			pathOnly = true
		case "--append":
			appendFile = true
		case "--add":
			if name != "" || i+2 >= len(args) {
				return errors.New("--add requires a name and file")
			}
			name, source = args[i+1], args[i+2]
			i += 2
		default:
			return fmt.Errorf("unknown state argument %q", args[i])
		}
	}
	if pathOnly && name != "" || appendFile && name == "" {
		return errors.New("--path cannot be combined with --add; --append requires --add")
	}
	if name != "" && (!filepath.IsLocal(name) || strings.Contains(name, "..") || !utf8.ValidString(name) || len(strings.Split(name, string(filepath.Separator))) > 2 || filepath.Clean(name) != name) {
		return errors.New("invalid state name")
	}
	return r.withState(row.Def.ID(), os.Stderr, func(dir string) error {
		current := filepath.Join(dir, "current")
		if name != "" {
			f, err := os.Open(source)
			if err != nil {
				return err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return errors.New("source must be a regular file")
			}
			data, err := io.ReadAll(io.LimitReader(f, jobsStateBytes+1))
			if err != nil {
				return err
			}
			if len(data) > jobsStateBytes {
				return errors.New("state exceeds 2 MiB")
			}
			// Stage the whole human tree so failed validation cannot partially edit it.
			staging, err := os.MkdirTemp(dir, ".human-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(staging)
			human := filepath.Join(current, "human")
			next := filepath.Join(staging, "human")
			if err := jobsCopyState(human, next, false); err != nil {
				return err
			}
			dst := filepath.Join(next, name)
			if appendFile {
				old, err := os.ReadFile(dst)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				data = append(old, data...)
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
				return err
			}
			if err := os.WriteFile(dst, data, 0600); err != nil {
				return err
			}
			if err := jobsCopyState(next, "", false); err != nil {
				return err
			}
			// Validation uses the staged tree; publish only the named file. Atomic
			// replacement avoids a crash window where human/ is absent.
			target := filepath.Join(human, name)
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			if err := writeJobsAtomic(target, data); err != nil {
				return err
			}
			return nil
		}
		if pathOnly {
			fmt.Fprintln(c.out, current)
			return nil
		}
		for _, owner := range []string{"agent", "human"} {
			root := filepath.Join(current, owner)
			if err := jobsCopyState(root, "", false); err != nil {
				return err
			}
			err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() {
					return nil
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				relative, _ := filepath.Rel(current, path)
				fmt.Fprintf(c.out, "%s\t%d bytes\t%s\n", jobsText(relative), info.Size(), jobsTime(info.ModTime()))
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}
