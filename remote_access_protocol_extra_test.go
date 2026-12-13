package main

import (
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/remote"
)

func TestPhoneIncludedPTYDispatch(t *testing.T) {
	tmuxTestServer(t, "ptln-review-pty-dispatch")
	_, phone := remoteInputFixture(t)
	t.Setenv("SHELL", "/bin/bash")
	defer exec.Command("tmux", "-L", phoneTerminalRegistry().Socket, "kill-server").Run()
	chooseRemoteAccess(t, "phone:new")
	call := phoneAccessWire(t, phone)
	opened := phoneWireOK(t, call, remote.Message{Type: "term_open", ID: "create", Data: map[string]int{"columns": 80, "rows": 24}})
	session := opened.Pane
	epoch := opened.Data.(map[string]any)["attachment"].(string)
	phoneWireOK(t, call, remote.Message{Type: "term_input", ID: epoch, Pane: session, Revision: 1, Data: base64.StdEncoding.EncodeToString([]byte("echo wire-pty\n"))})
	// A valid output ACK is intentionally silent. Following resize and detach
	// must succeed with the same attachment, proving ACK did not terminate it.
	call(remote.Message{Type: "term_ack", ID: epoch, Pane: session, Revision: 0})
	phoneWireOK(t, call, remote.Message{Type: "term_resize", ID: epoch, Pane: session, Data: map[string]int{"columns": 90, "rows": 25}})
	phoneWireOK(t, call, remote.Message{Type: "term_detach", ID: epoch, Pane: session})
	phoneWireOK(t, call, remote.Message{Type: "term_close", ID: "close", Pane: session})
	registry := phoneTerminalRegistry()
	rows, err := registry.List(phone)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestPhoneIncludedSubmitDispatch(t *testing.T) {
	tmuxTestServer(t, "ptln-review-submit-dispatch")
	_, phone := remoteInputFixture(t)
	pane, _ := remoteInputRecorder(t, true)
	call := phoneAccessWire(t, phone)
	old := remoteSubmitSnapshot
	t.Cleanup(func() { remoteSubmitSnapshot = old })
	// Stand-in composer retains the draft so Retry Enter is available.
	remoteSubmitSnapshot = func(string) (string, error) { return "› wire draft", nil }
	phoneWireOK(t, call, remote.Message{Type: "input", ID: "draft", Pane: pane, Kind: "text", Data: "wire draft"})
	deadline := time.Now().Add(3 * time.Second)
	ready := false
	for !ready && time.Now().Before(deadline) {
		for _, r := range call() {
			if r.Type == "input_delivery" && r.ID == "draft" && r.Data.(map[string]any)["retryInputId"] == "draft" {
				ready = true
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !ready {
		t.Fatal("retry draft not offered")
	}
	phoneWireOK(t, call, remote.Message{Type: "input_submit", ID: "retry", Pane: pane, Data: "draft"})
}

func TestPhoneIncludedJobsDispatch(t *testing.T) {
	tmuxTestServer(t, "ptln-review-jobs-dispatch")
	_, phone := remoteInputFixture(t)
	home := os.Getenv("HOME")
	repo := jobsTestRepo(t)
	store, err := jobs.DefaultStore()
	jobsTestOK(t, err)
	a := newJobsActions(home, store, nil)
	jobsTestOK(t, a.Save(repo, jobsTestJob("wire"), jobsTestCoord()))
	rows, err := a.Rows()
	jobsTestOK(t, err)
	run := jobs.Run{ID: "wire-run", JobID: rows[0].Def.ID(), State: jobs.Running, Started: time.Now(), Result: &jobs.Result{Summary: "wire job result"}}
	jobsTestOK(t, store.Prepare(&run))
	jobsTestOK(t, store.Save(run))
	chooseRemoteAccess(t, "jobs")
	result := phoneWireOK(t, phoneAccessWire(t, phone), remote.Message{Type: "jobs_detail", ID: "jobs", Pane: remoteJobKey(run.JobID), Data: map[string]any{}})
	if !strings.Contains(string(mustMarshalPhone(result.Data)), "wire job result") {
		t.Fatal(result)
	}
}
