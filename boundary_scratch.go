package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// scratchSource is the repository the recorded temporary folder holding path was made from, ""
// when path is in no such folder (or in one that copies nothing). path has its links resolved.
//
// A copy has no git link to its repository, so the record is what keeps it inside the
// repository's boundary. The error: path is in one of partyline's temporary folders and no
// readable record says what it was made from, so it cannot be said to be outside a boundary.
func scratchSource(path string) (string, error) {
	entries, _ := os.ReadDir(scratchRecords())
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(scratchRecords(), e.Name()))
		var rec scratchRecord
		if err != nil || json.Unmarshal(b, &rec) != nil || !filepath.IsAbs(rec.Path) {
			continue
		}
		if root := resolveDir(rec.Path); path == root || pathUnder(path, root) {
			return rec.Source, nil
		}
	}
	if inScratchRoot(path) {
		return "", fmt.Errorf("%s is one of partyline's temporary folders, and the record of the repository it was made from (in %s) is missing or cannot be read, so whether it is in a boundary is unknown", path, scratchRecords())
	}
	return "", nil
}

// inScratchRoot: path is where partyline makes its temporary folders: the loops' folder, or a
// ptln-* folder of the temporary directory.
func inScratchRoot(path string) bool {
	if root, err := loopScratchRoot(); err == nil && pathUnder(path, resolveDir(root)) {
		return true
	}
	rel, err := filepath.Rel(resolveDir(os.TempDir()), path)
	return err == nil && strings.HasPrefix(rel, "ptln-")
}
