package main

import (
	"strings"
	"testing"
)

// A pending batch is approved as a whole, so the phone gets every step's brief to show.
func TestRemoteLoopDetailNamesApprovalScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	briefs := []string{batchBrief("One", "Do one."), batchBrief("Two", "Do two.")}
	b, r, err := createBatch(repo, sessionWithKeys([]string{"pane:%7"}), []string{"true"}, "claude", briefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	applyBatchReview(r, b, []loopReview{{Engine: "claude"}})
	r, _ = loadLoopRun(r.ID)
	d := remoteLoopDetail(r)
	got, _ := d["batchBriefs"].([]string)
	if d["approvalScope"] != "batch" || len(got) != 2 || !strings.Contains(got[1], "Do two.") {
		t.Fatalf("pending batch detail: scope %v briefs %q", d["approvalScope"], got)
	}

	single := waitingRun(t, loopAwaiting)
	if d = remoteLoopDetail(single); d["approvalScope"] != "brief" || d["batchBriefs"] != nil {
		t.Fatalf("single brief detail: %v %v", d["approvalScope"], d["batchBriefs"])
	}
	single.State = loopBuilding
	if d = remoteLoopDetail(single); d["approvalScope"] != nil {
		t.Fatalf("running loop has an approval scope: %v", d["approvalScope"])
	}
}
