package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLoopEditWaitingAndStaleSave(t *testing.T) {
	r := waitingRun(t, loopAwaiting)
	view, err := loopEditRead(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft := loopEditDraft{Brief: goodBrief + "\nHuman clarification.\n", Config: view.Config}
	if err = loopEditSave(r.ID, view.Fingerprint, draft); err != nil {
		t.Fatal(err)
	}
	got, _ := loadLoopRun(r.ID)
	if got.State != loopAwaiting || got.Revision != r.Revision+1 {
		t.Fatalf("saved state %+v", got)
	}
	if err = loopEditSave(r.ID, view.Fingerprint, draft); err == nil {
		t.Fatal("stale edit overwrote a newer revision")
	}
	fresh, err := loopEditRead(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.State = loopBuilding
	if err = got.save(loopEvent{Type: "test-started"}); err != nil {
		t.Fatal(err)
	}
	if err = loopEditSave(r.ID, fresh.Fingerprint, draft); err == nil {
		t.Fatal("edited an active builder")
	}
	for _, state := range []string{loopBaseline, loopChecking, loopPaused, loopPRReady, loopStopped, loopFailed} {
		got.State = state
		_ = got.save(loopEvent{Type: "test-state"})
		if _, err = loopEditRead(r.ID); err == nil {
			t.Errorf("editor allowed %s", state)
		}
	}
}

func TestLoopEditQueuedApprovalDoesNotChangeActiveStep(t *testing.T) {
	_, b, r := approvedBatch(t)
	id := fmt.Sprintf("plan-%s-2", b.ID)
	view, err := loopEditRead(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Config.Reviewers) == 0 {
		t.Fatal("missing effective settings")
	}
	before := latestBrief(r)
	beforeConfig := configHash(r.Config)
	draft := loopEditDraft{Brief: batchBrief("Edited queued step", "Use the revised goal."), Config: view.Config}
	draft.Config.Failover = !draft.Config.Failover
	if err = loopEditSave(id, view.Fingerprint, draft); err != nil {
		t.Fatal(err)
	}
	active, _ := loadLoopRun(r.ID)
	if before != latestBrief(active) || beforeConfig != configHash(active.Config) {
		t.Fatal("queued edit changed active step")
	}
	b, _ = loadBatch(b.ID)
	if len(b.Runs) != 1 || b.Edits[2].Approved {
		t.Fatal("save started or approved the step")
	}
	if err = active.checkConfig(); err != nil {
		t.Fatalf("active config invalidated: %v", err)
	}
	_ = active.set(loopPRReady, "done", "ready", nil)
	nextID, err := batchNextStep(active)
	if err != nil {
		t.Fatal(err)
	}
	next, _ := loadLoopRun(nextID)
	if next.State != loopAwaiting || !strings.Contains(latestBrief(next), "Edited queued step") {
		t.Fatalf("edited step started without approval: %+v", next)
	}
	if _, err = os.Stat(loopFile(next.ID, "baseline.json")); !os.IsNotExist(err) {
		t.Fatal("baseline ran before fresh approval")
	}
	if err = loopEditSave(id, view.Fingerprint, draft); err == nil {
		t.Fatal("edited a step which left the backlog")
	}
	if err = loopApproveRun(next.ID, next.Revision); err != nil {
		t.Fatal(err)
	}
	b, _ = loadBatch(b.ID)
	if !b.Edits[2].Approved {
		t.Fatal("fresh approval not recorded")
	}
	next, _ = loadLoopRun(next.ID)
	if err = next.checkConfig(); err != nil {
		t.Fatal(err)
	}
}
