package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/remote"
)

func TestRemoteJobsReadOnlyAndArtifactBoundary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := jobsTestRepo(t)
	store, err := jobs.DefaultStore()
	jobsTestOK(t, err)
	a := newJobsActions(home, store, nil)
	jobsTestOK(t, a.Save(repo, jobsTestJob("news"), jobsTestCoord()))
	rows, err := a.Rows()
	jobsTestOK(t, err)
	def := rows[0].Def
	r := jobs.Run{ID: "test-read-only", JobID: def.ID(), State: jobs.Running, Notify: &jobs.Delivery{Status: "sending", Parts: []jobs.DeliveryPart{{Status: "sending"}}}, Started: time.Now(), Result: &jobs.Result{Token: "PRIVATE-TOKEN", Summary: "The published result"}}
	jobsTestOK(t, store.Prepare(&r))
	dir := store.Dir(r.JobID, r.ID)
	artifacts := filepath.Join(dir, "artifacts")
	jobsTestOK(t, os.MkdirAll(artifacts, 0700))
	path := filepath.Join(artifacts, "briefing.md")
	jobsTestOK(t, os.WriteFile(path, []byte("# The briefing"), 0600))
	r.Result.Artifacts = []string{path}
	jobsTestOK(t, store.Save(r))
	before, err := os.ReadFile(filepath.Join(dir, "run.json"))
	jobsTestOK(t, err)
	snapshot, err := remoteJobsSnapshot()
	jobsTestOK(t, err)
	raw, _ := json.Marshal(snapshot)
	if bytes.Contains(raw, []byte("PRIVATE-TOKEN")) || bytes.Contains(raw, []byte(home)) {
		t.Fatal("private run metadata exported")
	}
	if !bytes.Contains(raw, []byte(`"delivery":"sending"`)) {
		t.Fatal("view treated an in-flight POST as abandoned")
	}
	key := remoteJobKey(r.JobID)
	status, reason, data := remoteJobsDetail(remote.Message{Pane: key, Data: map[string]any{}})
	if status != "ok" {
		t.Fatal(reason)
	}
	raw, _ = json.Marshal(data)
	if bytes.Contains(raw, []byte("PRIVATE-TOKEN")) {
		t.Fatal("history leaked result token")
	}
	request := remote.Message{Pane: key, Data: map[string]any{"run": r.ID, "artifact": 0}}
	status, reason, data = remoteJobsDetail(request)
	if status != "ok" || !strings.Contains(data.(map[string]any)["content"].(string), "briefing") {
		t.Fatalf("artifact: %s %s", status, reason)
	}
	after, err := os.ReadFile(filepath.Join(dir, "run.json"))
	jobsTestOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("view recovered or changed a run")
	}
	outside := filepath.Join(home, "private")
	jobsTestOK(t, os.WriteFile(outside, []byte("DO NOT EXPORT"), 0600))
	jobsTestOK(t, os.Remove(path))
	jobsTestOK(t, os.Symlink(outside, path))
	if status, _, _ = remoteJobsDetail(request); status != "refused" {
		t.Fatal("followed an artifact symlink")
	}
	jobsTestOK(t, os.Remove(path))
	jobsTestOK(t, os.Remove(artifacts))
	external := t.TempDir()
	jobsTestOK(t, os.WriteFile(filepath.Join(external, "briefing.md"), []byte("outside directory"), 0600))
	jobsTestOK(t, os.Symlink(external, artifacts))
	if status, _, _ = remoteJobsDetail(request); status != "refused" {
		t.Fatal("followed an artifact-directory symlink")
	}
}
