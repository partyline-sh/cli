package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Containers on the lists: one `docker ps --format '{{json .}}' --no-trunc` per scan. A container
// carrying the sh.partyline.session label belongs to that session; a compose container belongs to
// the session whose compose.jsonl line names its working folder (and project, when the line has
// one) and was written up to 5 minutes before it was created, with no later line for that folder
// in between. The rest are started before tracking, with "probably <session>" where a guess can be
// made; a guess is never acted on. No docker, or a daemon that does not answer: no containers, no error.

// dockerRow is what docker ps prints per container (the fields used).
type dockerRow struct {
	ID        string `json:"ID"`
	Names     string `json:"Names"`
	Image     string `json:"Image"`
	Ports     string `json:"Ports"`
	CreatedAt string `json:"CreatedAt"`
	Labels    string `json:"Labels"`
}

// procDockerPS runs the real docker (never the wrapper); nil when there is none or it fails.
func procDockerPS() []byte {
	real, ok := realDockerPath("docker")
	if !ok {
		return nil
	}
	out, err := procRun(real, "ps", "--format", "{{json .}}", "--no-trunc")
	if err != nil {
		return nil
	}
	return out
}

func parseDockerPS(out []byte) []dockerRow {
	var rows []dockerRow
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var r dockerRow
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.ID != "" {
			rows = append(rows, r)
		}
	}
	return rows
}

func dockerLabels(s string) map[string]string {
	labels := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			labels[strings.TrimSpace(k)] = v
		}
	}
	return labels
}

// dockerPorts is the host ports of "0.0.0.0:5432->5432/tcp, :::5432->5432/tcp".
func dockerPorts(s string) []int {
	var ports []int
	for _, part := range strings.Split(s, ",") {
		host, _, ok := strings.Cut(strings.TrimSpace(part), "->")
		if !ok {
			continue
		}
		i := strings.LastIndex(host, ":")
		if p, err := strconv.Atoi(host[i+1:]); err == nil && p > 0 {
			ports = addPort(ports, p)
		}
	}
	return ports
}

func dockerCreated(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05 -0700 MST", s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func readComposeLines() []composeLine {
	b, err := os.ReadFile(composeLogPath())
	if err != nil {
		return nil
	}
	var lines []composeLine
	for _, raw := range strings.Split(string(b), "\n") {
		var l composeLine
		if json.Unmarshal([]byte(raw), &l) == nil && l.Session != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// composeOwner is the line a compose container belongs to, or the last line for its folder written
// before it (a later start in that folder: only a guess).
func composeOwner(lines []composeLine, dir, project string, created time.Time) (owner, guess *composeLine) {
	var last *composeLine
	for i := range lines {
		l := &lines[i]
		if filepath.Clean(l.Folder) != filepath.Clean(dir) || l.At.After(created) {
			continue
		}
		if last == nil || l.At.After(last.At) {
			last = l
		}
	}
	if last == nil {
		return nil, nil
	}
	if created.Sub(last.At) <= composeWindow && (last.Project == "" || last.Project == project) {
		return last, nil
	}
	return nil, last
}

// containers puts this scan's containers on the lists; with no answer from docker the lists keep
// the containers they had.
func (t *procTracker) containers(st *procState, out []byte, now time.Time) {
	if out == nil {
		return
	}
	byID := map[string]*procSession{}
	for _, s := range st.Sessions {
		byID[s.ID] = s
		kept := s.Entries[:0]
		for _, e := range s.Entries {
			if !e.isContainer() {
				kept = append(kept, e)
			}
		}
		s.Entries = kept
	}
	lines := readComposeLines()
	for _, r := range parseDockerPS(out) {
		labels := dockerLabels(r.Labels)
		created := dockerCreated(r.CreatedAt)
		e := procEntry{Container: r.ID, Name: r.Names, Image: r.Image, Ports: dockerPorts(r.Ports), Created: procStamp(created)}
		if s := byID[labels[dockerSessionLabel]]; s != nil {
			e.Match = procStartedHere
			s.Entries = append(s.Entries, e)
			continue
		}
		dir := labels["com.docker.compose.project.working_dir"]
		var guess string
		if dir != "" {
			owner, later := composeOwner(lines, dir, labels["com.docker.compose.project"], created)
			if owner != nil && byID[owner.Session] != nil {
				e.Match = procByCompose
				byID[owner.Session].Entries = append(byID[owner.Session].Entries, e)
				continue
			}
			if later != nil && byID[later.Session] != nil {
				guess = byID[later.Session].Name
			}
			for _, s := range st.Sessions {
				if guess == "" && s.open() && s.Dir != "" && (filepath.Clean(dir) == filepath.Clean(s.Dir) || pathUnder(dir, s.Dir)) {
					guess = s.Name
				}
			}
		}
		if guess != "" {
			e.Probably = []string{guess}
		}
		st.Before = append(st.Before, e)
	}
}
