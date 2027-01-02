package cluster

import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// Indexed generations are complete replacements for one logical source.
// Day and offset retain the original usage index's calendar boundary.
type IndexLine struct {
	Day     string `json:"day"`
	Offset  string `json:"offset"`
	Engine  string `json:"engine"`
	Model   string `json:"model"`
	Role    string `json:"role"`
	Tokens  Tokens `json:"tokens"`
	Missing int    `json:"missing"`
}
type IndexEntry struct {
	Source   string      `json:"source"`
	Sequence int64       `json:"sequence"`
	Lines    []IndexLine `json:"lines"`
}
type IndexSummary struct {
	Worker string `json:"worker"`
	IndexLine
}

var usageTag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._ -]{0,99}$`)
var offset = regexp.MustCompile(`^[+-](0[0-9]|1[0-4]):[0-5][0-9]$`)

func (e IndexEntry) valid() bool {
	if !digest.MatchString(e.Source) || e.Sequence < 1 || len(e.Lines) > 4096 {
		return false
	}
	for _, l := range e.Lines {
		if _, err := time.Parse(time.DateOnly, l.Day); err != nil || !offset.MatchString(l.Offset) || !usageTag.MatchString(l.Model) || !usageTag.MatchString(l.Role) || !usageTag.MatchString(l.Engine) || l.Missing < 0 {
			return false
		}
		for _, v := range []int64{l.Tokens.Input, l.Tokens.CacheRead, l.Tokens.CacheWrite, l.Tokens.Output} {
			if v < 0 || v > 1e15 {
				return false
			}
		}
	}
	return true
}

// A logical history copied to another enrolled machine keeps its existing
// origin. Only that first origin can publish a replacement generation.
func (s *Store) SyncIndex(worker string, entries []IndexEntry) error {
	if len(entries) > 256 {
		return ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM machines WHERE id=? AND state IN ('ready','paused','draining'))", worker).Scan(&ok); err != nil || !ok {
		return ErrDenied
	}
	for _, e := range entries {
		if !e.valid() {
			return ErrDenied
		}
		data, err := json.Marshal(e.Lines)
		if err != nil {
			return err
		}
		var owner, previous string
		var seq int64
		err = tx.QueryRow("SELECT worker,seq,lines FROM indexed_usage WHERE source=?", e.Source).Scan(&owner, &seq, &previous)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.Exec("INSERT INTO indexed_usage(source,worker,seq,lines) VALUES(?,?,?,?)", e.Source, worker, e.Sequence, string(data))
		case err != nil:
			return err
		case owner != worker || e.Sequence < seq:
			continue
		case e.Sequence == seq:
			if previous != string(data) {
				return ErrDenied
			}
			continue
		default:
			_, err = tx.Exec("UPDATE indexed_usage SET seq=?,lines=? WHERE source=? AND worker=?", e.Sequence, string(data), e.Source, worker)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) IndexReport(from, to string) ([]IndexSummary, error) {
	rows, err := s.Query(`SELECT worker,json_extract(value,'$.day') day,json_extract(value,'$.offset') utc_offset,
 json_extract(value,'$.engine') engine,json_extract(value,'$.model') model,json_extract(value,'$.role') role,
 sum(json_extract(value,'$.tokens.input')),sum(json_extract(value,'$.tokens.cacheRead')),sum(json_extract(value,'$.tokens.cacheWrite')),sum(json_extract(value,'$.tokens.output')),sum(json_extract(value,'$.missing'))
 FROM indexed_usage,json_each(lines) WHERE day BETWEEN ? AND ? GROUP BY worker,day,utc_offset,engine,model,role ORDER BY day DESC,worker,model,role`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IndexSummary{}
	for rows.Next() {
		var v IndexSummary
		if err := rows.Scan(&v.Worker, &v.Day, &v.Offset, &v.Engine, &v.Model, &v.Role, &v.Tokens.Input, &v.Tokens.CacheRead, &v.Tokens.CacheWrite, &v.Tokens.Output, &v.Missing); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
