package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// Only stdout is parsed. Oversized lines are discarded without affecting output.log
// or engine execution. One exec copy goroutine owns this writer.
type jobsActivityWriter struct {
	mu          sync.Mutex
	finished    bool
	log         io.Writer
	dir, engine string
	secrets     []string
	pending     []byte
	dropping    bool
	entries     []jobs.Activity
	summary     jobs.ActivitySummary
}

const jobsActivityLineLimit = 1024 * 1024

// jobsActivitySecretNames are name fragments that mark an environment value as a
// secret. Other values (LANG=C, SHLVL=1) are ordinary words and are never redacted.
var jobsActivitySecretNames = []string{"KEY", "TOKEN", "SECRET", "PASS", "AUTH", "CREDENTIAL", "COOKIE", "SESSION"}

// jobsActivityNotSecret names known flags that match a secret fragment but hold none.
// Both are set to 1 in Claude Code sessions; redacting "1" as a word cut it out of
// "Claude Code 1.0" in activity. Values are never exempt: PASSWORD=on stays redacted.
var jobsActivityNotSecret = map[string]bool{
	"CLAUDE_CODE_SESSION_ATTENDED": true, // matches SESSION
	"CLAUDE_CODE_CHILD_SESSION":    true, // matches SESSION
}

// jobsActivitySecrets selects the values of secret-named variables from the engine's
// and the supervisor's environments. PTLN_JOB_TOKEN matches by name; the caller also
// passes the token explicitly. jobs.ParseActivity matches short values as whole words.
func jobsActivitySecrets(envs ...[]string) []string {
	var out []string
	for _, env := range envs {
		for _, kv := range env {
			name, value, ok := strings.Cut(kv, "=")
			if !ok || value == "" || jobsActivityNotSecret[name] {
				continue
			}
			upper := strings.ToUpper(name)
			for _, part := range jobsActivitySecretNames {
				if strings.Contains(upper, part) {
					out = append(out, value)
					break
				}
			}
		}
	}
	return out
}

func (w *jobsActivityWriter) Write(p []byte) (int, error) {
	n, err := w.log.Write(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return n, err
	}
	for _, b := range p[:n] {
		if b == '\n' {
			if !w.dropping {
				w.line(w.pending)
			}
			w.pending, w.dropping = w.pending[:0], false
		} else if !w.dropping {
			if len(w.pending) >= jobsActivityLineLimit {
				w.pending, w.dropping = w.pending[:0], true
			} else {
				w.pending = append(w.pending, b)
			}
		}
	}
	return n, err
}

func (w *jobsActivityWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.finished {
		return
	}
	w.finished = true
	if !w.dropping && len(w.pending) > 0 {
		w.line(w.pending)
	}
	w.pending = nil
}

func (w *jobsActivityWriter) line(line []byte) {
	entries, usage := jobs.ParseActivity(w.engine, line, time.Now(), w.secrets...)
	if len(entries) == 0 && usage == nil {
		return
	}
	w.summary.Observe(entries, usage)
	compact := len(w.entries)+len(entries) > 500
	w.entries = append(w.entries, entries...)
	if len(w.entries) > 500 {
		w.entries = append([]jobs.Activity(nil), w.entries[len(w.entries)-500:]...)
	}
	// Atomic replacement keeps each file readable during compaction. Errors in
	// telemetry are deliberately isolated from engine execution.
	var data bytes.Buffer
	path := filepath.Join(w.dir, "activity.jsonl")
	if compact {
		for _, entry := range w.entries {
			_ = json.NewEncoder(&data).Encode(entry)
		}
		if os.WriteFile(path+".tmp", data.Bytes(), 0600) == nil {
			_ = os.Rename(path+".tmp", path)
		}
	} else {
		for _, entry := range entries {
			_ = json.NewEncoder(&data).Encode(entry)
		}
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600); err == nil {
			_, _ = f.Write(data.Bytes())
			_ = f.Close()
		}
	}
	_ = writeJobsJSON(filepath.Join(w.dir, "activity-summary.json"), w.summary)
}
