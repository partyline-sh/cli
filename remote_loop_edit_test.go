package main

import (
	"fmt"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestRemoteLoopEditRejectsChangedBatchAndDeduplicatesSave(t *testing.T) {
	_, batch, active := approvedBatch(t)
	store, phone := remoteInputFixture(t)
	now := time.Now()
	id := fmt.Sprintf("plan-%s-2", batch.ID)
	prepare := func(key string) map[string]any {
		result := store.handle(phone, remote.Message{Type: "loop_prepare", ID: key, Pane: id, Data: map[string]any{"action": "edit"}}, now)
		if result.Status != "ok" {
			t.Fatalf("prepare: %+v", result)
		}
		return result.Data.(map[string]any)
	}
	command := func(key string, ch map[string]any, draft loopEditDraft) remote.Message {
		return remote.Message{Type: "loop_action", ID: key, Pane: id, Data: map[string]any{"action": "edit", "token": ch["token"], "code": ch["code"], "revision": ch["revision"], "edit": draft}}
	}
	view, err := loopEditRead(id)
	if err != nil {
		t.Fatal(err)
	}
	ch := prepare("prepare-old")
	first := loopEditDraft{Brief: batchBrief("Desktop revision", "Preserve this edit."), Config: view.Config}
	if err = loopEditSave(id, view.Fingerprint, first); err != nil {
		t.Fatal(err)
	}
	if result := store.handle(phone, command("save-stale", ch, loopEditDraft{Brief: goodBrief, Config: view.Config}), now); result.Status != "refused" {
		t.Fatal("stale phone overwrote a desktop edit")
	}
	ch = prepare("prepare-fresh")
	draft := loopEditDraft{Brief: batchBrief("Phone revision", "Save once without starting."), Config: view.Config}
	msg := command("save-once", ch, draft)
	if result := store.handle(phone, msg, now); result.Status != "ok" {
		t.Fatalf("save: %+v", result)
	}
	if result := store.handle(phone, msg, now.Add(time.Second)); result.Status != "ok" {
		t.Fatalf("duplicate result: %+v", result)
	}
	got, err := loadBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Edits[2].Brief != draft.Brief || got.Edits[2].Approved || len(got.Runs) != 1 {
		t.Fatal("save started, approved or lost the queued draft")
	}
	current, _ := loadLoopRun(active.ID)
	if current.State != active.State || configHash(current.Config) != configHash(active.Config) {
		t.Fatal("queued edit changed the active step")
	}
}
