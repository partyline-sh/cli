package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/cluster"
)

// Optional local projection supplied by a trusted operator. The page only reads
// this allowlist. Browser requests never start an SSH session or provider CLI.
type dashboardSnapshot struct {
	At       time.Time `json:"at"`
	Host     string    `json:"host"`
	Active   bool      `json:"active"`
	Stale    bool      `json:"stale"`
	Machines []struct {
		Name      string          `json:"name"`
		State     string          `json:"state"`
		Online    bool            `json:"online"`
		Active    int             `json:"active"`
		Version   string          `json:"version"`
		LastSeen  *time.Time      `json:"lastSeen"`
		Available *int64          `json:"availableBytes"`
		Health    *cluster.Health `json:"health"`
		Codex     string          `json:"codex,omitempty"`
		Claude    string          `json:"claude,omitempty"`
	} `json:"machines"`
	Loops []struct {
		Branch    string    `json:"branch"`
		State     string    `json:"state"`
		Started   time.Time `json:"started"`
		Phase     string    `json:"phase"`
		Step      int       `json:"step"`
		Steps     int       `json:"steps"`
		Round     int       `json:"round"`
		Builder   string    `json:"builder"`
		Reviewers string    `json:"reviewers"`
		Cost      *float64  `json:"cost"`
		Partial   bool      `json:"partial"`
	} `json:"loops"`
	Job *struct {
		Name     string   `json:"name"`
		Schedule string   `json:"schedule"`
		Next     string   `json:"next"`
		Enabled  bool     `json:"enabled"`
		State    string   `json:"state"`
		Delivery string   `json:"delivery"`
		Model    string   `json:"model"`
		Last     string   `json:"last"`
		Estimate *float64 `json:"estimate"`
	} `json:"job,omitempty"`
}

func readDashboard(now time.Time) *dashboardSnapshot {
	file, err := os.OpenFile(filepath.Join(stateDir(), "cluster", "dashboard.json"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil
	}
	invalid := &dashboardSnapshot{Stale: true}
	if err != nil {
		return invalid
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256<<10 {
		return invalid
	}
	var d dashboardSnapshot
	b, err := io.ReadAll(io.LimitReader(file, 256<<10+1))
	if err != nil || len(b) > 256<<10 || json.Unmarshal(b, &d) != nil || d.At.IsZero() || d.Host == "" || len(d.Machines) > 100 || len(d.Loops) > 100 {
		return invalid
	}
	age := now.Sub(d.At)
	d.Stale = age > 90*time.Second || age < -5*time.Second
	return &d
}
