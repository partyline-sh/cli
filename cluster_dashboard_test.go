package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClusterDashboardSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	if readDashboard(now) != nil {
		t.Fatal("dashboard visible without an export")
	}
	dir := filepath.Join(stateDir(), "cluster")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "dashboard.json")
	raw := []byte(`{"host":"example","at":"2026-12-13T12:00:00Z","machines":[{"name":"build","codex":"Signed in","credentials":"private-marker"}],"loops":[{"branch":"example","partial":true,"cost":0.5,"prompt":"private-marker"}],"job":{"name":"daily","log":"private-marker"}}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	got := readDashboard(now)
	if got.Stale || !got.Loops[0].Partial || got.Machines[0].Codex != "Signed in" || got.Job.Name != "daily" {
		t.Fatal(got)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "private-marker") {
		t.Fatal("unexpected raw field")
	}
	if !readDashboard(now.Add(91*time.Second)).Stale || !readDashboard(now.Add(-time.Minute)).Stale {
		t.Fatal("stale or future clock reported live")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if readDashboard(now).Host != "" {
		t.Fatal("accepted public file")
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	if readDashboard(now).Host != "" {
		t.Fatal("accepted symlink")
	}
}
