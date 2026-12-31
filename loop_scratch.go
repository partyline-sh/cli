package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Temporary folders partyline makes for loops, each recorded in partyline's own state before
// anything is put in it. Only a recorded folder is ever deleted, and only while it is still the
// directory that was recorded: a name that looks right proves nothing. Builders cannot write the
// records (their sandbox keeps them out of ~/.partyline).

const (
	scratchKeepFailed = 24 * time.Hour // a failed loop's folder stays for a look
	scratchOrphanAge  = 2 * time.Hour  // a dead process's folder: a container it started may outlive it
)

type scratchRecord struct {
	Path    string    `json:"path"`
	Dev     uint64    `json:"dev"`
	Inode   uint64    `json:"inode"`
	Owner   string    `json:"owner,omitempty"` // a loop or batch id, for a folder that lives with it
	PID     int       `json:"pid,omitempty"`   // else the process using it
	Created time.Time `json:"created"`
	// Source is the repository the folder's contents were made from. A copy has no git link to
	// its repository, so this is how a data boundary still covers it (boundary_member.go).
	Source string `json:"source,omitempty"`
}

func scratchRecords() string { return filepath.Join(stateDir(), "scratch") }

// loopScratchRoot holds the loops' folders. Short, because a unix socket's path has to fit in 104
// bytes, and outside ~/.partyline, which builders must not write.
func loopScratchRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Caches", "sh.partyline", "l"), nil
	}
	return filepath.Join(home, ".cache", "partyline", "l"), nil
}

func dirIdentity(path string) (dev, inode uint64, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || int(st.Uid) != os.Getuid() {
		return 0, 0, fmt.Errorf("%s is not a folder of this user", path)
	}
	return uint64(st.Dev), uint64(st.Ino), nil
}

func saveScratch(name string, r scratchRecord) error {
	var err error
	if r.Dev, r.Inode, err = dirIdentity(r.Path); err != nil {
		return err
	}
	r.Created = time.Now().UTC()
	if err := os.MkdirAll(scratchRecords(), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(r)
	file := filepath.Join(scratchRecords(), name+".json")
	if err := os.WriteFile(file+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// newScratch is a recorded temporary folder for this process. release deletes it; if the process
// dies first, the watcher does. source is the repository its contents will be made from, "" for
// a folder that holds nothing of a repository's.
func newScratch(pattern, source string) (dir string, release func(), err error) {
	if dir, err = os.MkdirTemp("", pattern); err != nil {
		return "", func() {}, err
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	name := "p" + hex.EncodeToString(id[:])
	// Unrecorded, a folder is only not swept. But the record is also what keeps a copy of a
	// repository inside that repository's data boundary, so a copy of one is not made without it.
	if err := saveScratch(name, scratchRecord{Path: dir, PID: os.Getpid(), Source: source}); err != nil && source != "" {
		if b, berr := boundaryFor(source); b != nil || berr != nil {
			_ = os.RemoveAll(dir)
			return "", func() {}, fmt.Errorf("could not record the temporary copy of %s, which is in a data boundary: %w", source, err)
		}
	}
	return dir, func() {
		if removeTree(dir) == nil {
			_ = os.Remove(filepath.Join(scratchRecords(), name+".json"))
		}
	}, nil
}

// scratchOwner: a batch's steps share one folder, so a later step reuses the build cache.
func scratchOwner(r *loopRun) string {
	if r.Batch != "" {
		return "batch-" + r.Batch
	}
	return r.ID
}

// loopScratch is r's folder, made and recorded on first use.
func loopScratch(r *loopRun) (string, error) {
	root, err := loopScratchRoot()
	if err != nil {
		return "", err
	}
	owner := scratchOwner(r)
	dir, record := filepath.Join(root, strings.TrimPrefix(owner, "batch-")), filepath.Join(scratchRecords(), "o"+owner+".json")
	if b, err := os.ReadFile(record); err == nil {
		var rec scratchRecord
		if json.Unmarshal(b, &rec) == nil && rec.Path == dir && rec.intact() {
			return dir, nil
		}
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	// Mkdir, not MkdirAll: a folder already there without its record is not ours to use or delete.
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	if err := saveScratch("o"+owner, scratchRecord{Path: dir, Owner: owner, Source: r.Repo}); err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return dir, nil
}

// scratchEnv points a Codex builder's temporary files and Go cache at dir. zsh writes here-documents
// to TMPPREFIX, which is otherwise under /tmp.
func scratchEnv(env []string, dir string) ([]string, error) {
	env = withoutEnv(env, "TMPDIR", "TMP", "TEMP", "TMPPREFIX", "GOTMPDIR", "GOCACHE")
	cache := filepath.Join(dir, "go")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return nil, err
	}
	for _, k := range []string{"TMPDIR", "TMP", "TEMP", "GOTMPDIR"} {
		env = append(env, k+"="+dir)
	}
	return append(env, "TMPPREFIX="+filepath.Join(dir, "zsh"), "GOCACHE="+cache), nil
}

// intact: the folder is still the one that was recorded, not a replacement or a link.
func (r scratchRecord) intact() bool {
	dev, inode, err := dirIdentity(r.Path)
	return err == nil && dev == r.Dev && inode == r.Inode
}

// removeTree deletes dir. Go's module cache makes its folders read-only, so they are opened up
// first; links are removed, never followed.
func removeTree(dir string) error {
	err := os.RemoveAll(dir)
	if err == nil {
		return nil
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
			if err != nil {
				return nil
			}
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// sweepScratch deletes the recorded folders nothing needs any more.
func sweepScratch(now time.Time) {
	lock, ok := claimSweep("sweepScratch")
	if !ok {
		return
	}
	defer lock.Close()
	entries, err := os.ReadDir(scratchRecords())
	report := storageHealth{Last: controlTime(now)}
	defer func() { _ = writeJobsJSON(scratchHealthPath(), report) }()
	if err != nil && !os.IsNotExist(err) {
		report.Failed++
		return
	}
	if len(entries) == 0 {
		return
	}
	runs, contractors := loopRuns(), loadContractors()
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		file := filepath.Join(scratchRecords(), e.Name())
		b, err := os.ReadFile(file)
		var rec scratchRecord
		if err != nil || json.Unmarshal(b, &rec) != nil || !filepath.IsAbs(rec.Path) {
			report.Failed++
			continue
		}
		if !scratchDone(rec, runs, contractors, now) {
			report.Kept++
			continue
		}
		if _, err := os.Lstat(rec.Path); os.IsNotExist(err) {
			_ = os.Remove(file)
			continue
		}
		if !rec.intact() {
			report.Failed++
			continue
		}
		if err := removeTree(rec.Path); err != nil {
			report.Failed++
			continue // tried again on the next sweep
		}
		report.Removed++
		scratchLog(now, rec)
		_ = os.Remove(file)
	}
}

// scratchDone: nothing uses rec's folder any more.
func scratchDone(rec scratchRecord, runs []*loopRun, contractors []*contractor, now time.Time) bool {
	if rec.Owner == "" {
		return rec.PID > 0 && !pidAlive(rec.PID) && now.Sub(rec.Created) > scratchOrphanAge
	}
	if now.Sub(rec.Created) < time.Minute {
		return false // its run may not be saved yet
	}
	for _, r := range runs {
		if scratchOwner(r) != rec.Owner {
			continue
		}
		if r.live() || r.State == loopFailed && now.Sub(tabLastChange(r)) < scratchKeepFailed {
			return false
		}
		for _, c := range contractors {
			if c.Loop == r.ID && (c.State == "running" || c.State == "starting") {
				return false
			}
		}
	}
	return true
}

func scratchLog(now time.Time, rec scratchRecord) {
	f, err := os.OpenFile(filepath.Join(stateDir(), "scratch-deleted.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintf(f, "%s %s %s\n", now.UTC().Format(time.RFC3339), rec.Path, rec.Owner)
		_ = f.Close()
	}
}

// scratchSweeper runs sweepScratch from the watcher's tick, once a minute and never twice at once:
// deleting a large cache takes longer than a tick.
func scratchSweeper() func() {
	busy := make(chan struct{}, 1)
	var last time.Time
	return func() {
		if time.Since(last) < time.Minute {
			return
		}
		select {
		case busy <- struct{}{}:
			last = time.Now()
			go func() { defer func() { <-busy }(); sweepScratch(time.Now()) }()
		default:
		}
	}
}
