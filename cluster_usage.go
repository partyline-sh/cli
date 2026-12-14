package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

type clusterUsageOutbox struct {
	Sequence int64
	Sources  map[string]clusterUsageState
}
type clusterUsageState struct {
	Hash    string
	Pending *cluster.IndexEntry
}

var clusterIndexLabel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._ -]{0,99}$`)

func clusterUsageLabel(value string) string {
	if !clusterIndexLabel.MatchString(value) {
		return "unknown"
	}
	return value
}

type clusterDimensions struct{ day, offset, engine, model, role string }

// Key jobs and loops by run identity, and transcripts by engine/session.
// Untitled histories stay origin-scoped. Source paths never enter the wire format.
func clusterIndexLines(ix *usageIndex, rows []usageRow, worker string) map[string][]cluster.IndexLine {
	type source struct {
		key  string
		tied bool
	}
	sources := map[int]source{}
	for key, v := range ix.Sources {
		sources[v.ID] = source{key, v.Tied != ""}
	}
	groups := map[string]map[clusterDimensions]cluster.IndexLine{}
	for _, row := range rows {
		src, ok := sources[row.Source]
		if !ok || src.tied {
			continue
		}
		key := src.key
		if !strings.HasPrefix(key, "job:") && !strings.HasPrefix(key, "loop:") {
			if row.Session != "" {
				key = "session:" + row.Engine + ":" + row.Session
			} else {
				key = worker + ":" + src.key
			}
		}
		id := cluster.Fingerprint(key)
		role := "session"
		if row.Kind != "" {
			role = clusterUsageLabel(row.Kind)
		}
		d := clusterDimensions{row.Day, row.Offset, clusterUsageLabel(row.Engine), clusterUsageLabel(row.Model), role}
		if groups[id] == nil {
			groups[id] = map[clusterDimensions]cluster.IndexLine{}
		}
		line := groups[id][d]
		line.Day, line.Offset, line.Engine, line.Model, line.Role = d.day, d.offset, d.engine, d.model, d.role
		line.Tokens.Input += row.Input
		line.Tokens.Output += row.Output
		line.Tokens.CacheRead += row.CacheRead
		line.Tokens.CacheWrite += row.CacheWrite
		if row.Unreported {
			line.Missing++
		}
		groups[id][d] = line
	}
	result := map[string][]cluster.IndexLine{}
	for id, lines := range groups {
		for _, v := range lines {
			result[id] = append(result[id], v)
		}
		slices.SortFunc(result[id], func(a, b cluster.IndexLine) int {
			av := []string{a.Day, a.Offset, a.Engine, a.Model, a.Role}
			bv := []string{b.Day, b.Offset, b.Engine, b.Model, b.Role}
			return slices.Compare(av, bv)
		})
	}
	return result
}
func (b *clusterUsageOutbox) stage(current map[string][]cluster.IndexLine) {
	if b.Sources == nil {
		b.Sources = map[string]clusterUsageState{}
	}
	// A tied transcript or a rebuilt index can remove a previously counted
	// source. An empty generation replaces the old contribution atomically.
	for id := range b.Sources {
		if _, ok := current[id]; !ok {
			current[id] = []cluster.IndexLine{}
		}
	}
	for id, lines := range current {
		raw, _ := json.Marshal(lines)
		hash := cluster.Fingerprint(string(raw))
		if b.Sources[id].Hash == hash {
			continue
		}
		b.Sequence++
		entry := cluster.IndexEntry{Source: id, Sequence: b.Sequence, Lines: lines}
		b.Sources[id] = clusterUsageState{hash, &entry}
	}
}
func (n clusterNode) syncUsage(ctx context.Context, c clusterConfig) error {
	return withJobsFileLock(filepath.Join(n.dir, "usage.lock"), func() error {
		path := filepath.Join(n.dir, "usage-outbox.json")
		var outbox clusterUsageOutbox
		if err := readJobsJSON(path, &outbox); err != nil {
			return err
		}
		var current map[string][]cluster.IndexLine
		if err := withUsageIndex(func(ix *usageIndex, rows []usageRow) ([]usageRow, error) {
			added, cov, notes := usageAdvance(ix, usageBudget)
			if cov.State == "complete" && len(cov.Unreadable) == 0 && (notes["opencode"] == "" || notes["opencode"] == "no store found") {
				r := usageCurrent(ix, append(rows[:len(rows):len(rows)], added...))
				current = clusterIndexLines(ix, r, cluster.Fingerprint(c.Token))
			}
			return added, nil
		}); err != nil {
			return err
		}
		if current != nil {
			before := outbox.Sequence
			outbox.stage(current)
			if before != outbox.Sequence {
				if err := writeJobsJSON(path, outbox); err != nil {
					return err
				}
			}
		}
		var batch []cluster.IndexEntry
		size := 2
		send := func() error {
			if len(batch) == 0 {
				return nil
			}
			if err := clusterCall(ctx, c, "/index", batch, nil); err != nil {
				return err
			}
			for _, e := range batch {
				st := outbox.Sources[e.Source]
				st.Pending = nil
				outbox.Sources[e.Source] = st
			}
			batch = nil
			size = 2
			return writeJobsJSON(path, outbox)
		}
		for _, s := range outbox.Sources {
			if s.Pending == nil {
				continue
			}
			raw, _ := json.Marshal(s.Pending)
			if len(raw) > 120<<10 {
				return errors.New("one usage source exceeds the bounded transfer size")
			}
			if size+len(raw) > 120<<10 || len(batch) >= 128 {
				if err := send(); err != nil {
					return err
				}
			}
			batch = append(batch, *s.Pending)
			size += len(raw) + 1
		}
		if err := send(); err != nil {
			return err
		}
		if current == nil {
			return errors.New("usage index incomplete; retained the last complete generation")
		}
		return nil
	})
}
func (n clusterNode) shareUsage(ctx context.Context, c clusterConfig) {
	for {
		if err := n.syncUsage(ctx, c); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "usage sync:", jobsText(err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}
func clusterIndexedUsage(w http.ResponseWriter, r *http.Request) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	today := time.Now().UTC()
	if from == "" {
		from = today.AddDate(0, 0, -6).Format(time.DateOnly)
	}
	if to == "" {
		to = today.Format(time.DateOnly)
	}
	start, e := time.Parse(time.DateOnly, from)
	end, f := time.Parse(time.DateOnly, to)
	if e != nil || f != nil || end.Before(start) || end.Sub(start) > 366*24*time.Hour {
		http.Error(w, "choose an inclusive date range of at most 366 days", 400)
		return
	}
	n, e := localCluster()
	if e != nil {
		http.Error(w, "machine home unavailable", 500)
		return
	}
	db, e := n.database()
	if e != nil {
		http.Error(w, "coordinator required", 409)
		return
	}
	defer db.Close()
	rows, e := db.IndexReport(from, to)
	if e != nil {
		http.Error(w, "usage unavailable", 500)
		return
	}
	clusterJSON(w, map[string]any{"from": from, "to": to, "rows": rows})
}
