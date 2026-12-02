package jobs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Page scans metadata one record at a time and retains at most limit+1 records.
// It never opens output, activity, result or artifact files. A cursor includes
// the ID to give starts with the same timestamp a stable order.
func (s Store) Page(before *Run, limit int) ([]Run, bool, error) {
	if limit < 1 {
		return nil, false, nil
	}
	var page []Run
	err := filepath.WalkDir(s.Root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(s.Root, path)
		if err != nil {
			return err
		}
		depth := len(strings.Split(rel, string(filepath.Separator)))
		if e.IsDir() {
			if depth > 2 {
				return filepath.SkipDir
			}
			return nil
		}
		if depth != 3 || e.Name() != "run.json" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var r Run
		if json.Unmarshal(b, &r) != nil || r.JobID == "" || validRunID(r.ID) != nil {
			return nil
		}
		if before != nil && !RunNewer(*before, r) {
			return nil
		}
		r.RecoverDelivery()
		page = append(page, r)
		sort.Slice(page, func(i, j int) bool { return RunNewer(page[i], page[j]) })
		if len(page) > limit+1 {
			page[limit+1] = Run{}
			page = page[:limit+1]
		}
		return nil
	})
	more := len(page) > limit
	if more {
		page = page[:limit]
	}
	return page, more, err
}

func RunNewer(a, b Run) bool {
	if !a.Started.Equal(b.Started) {
		return a.Started.After(b.Started)
	}
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	return a.JobID > b.JobID
}
