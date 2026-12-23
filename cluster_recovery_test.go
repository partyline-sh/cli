package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

func TestClusterOfferPaging(t *testing.T) {
	offers := make([]cluster.Spec, 520)
	offers[256].Job = "target"
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in clusterPoll
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Eligible) > 256 {
			t.Error("bad page")
			w.WriteHeader(400)
			return
		}
		polls++
		var response clusterReply
		for _, s := range in.Eligible {
			if s.Job == "target" {
				response.Task = &cluster.Task{Spec: s}
			}
		}
		clusterJSON(w, response)
	}))
	defer srv.Close()
	task, err := pollOffers(context.Background(), clusterConfig{URL: srv.URL}, clusterPoll{Eligible: offers})
	if err != nil || task == nil || task.Job != "target" || polls != 2 {
		t.Fatalf("polls=%d err=%v", polls, err)
	}
}

func TestClusterRestoreReceipt(t *testing.T) {
	db, err := cluster.Open(t.TempDir())
	jobsTestOK(t, err)
	defer db.Close()
	now := time.Now()
	key, err := cluster.Secret()
	jobsTestOK(t, err)
	id := cluster.Fingerprint(key)
	inv, err := db.Invite(now)
	jobsTestOK(t, err)
	jobsTestOK(t, db.Enroll(inv.Invitation, key, "worker", now))
	jobsTestOK(t, db.Action(id, "approve", id))
	for i := range 2 {
		slot := now.Add(time.Duration(i) * time.Hour)
		spec := cluster.Spec{Job: "test", Head: "abc", Definition: "fixture"}
		if i == 1 {
			jobsTestOK(t, db.Schedule(spec, slot, "queued"))
		}
		task := cluster.Task{ID: cluster.TaskID(spec.Job, slot), Worker: id, Spec: spec, Slot: slot, Attempt: 1, State: "assigned"}
		result := cluster.Result{ID: task.ID, Attempt: 1, State: "succeeded", Delivery: "delivered"}
		usage := cluster.Generation{Source: task.ID, Generation: 1}
		jobsTestOK(t, db.RestoreReceipt(task, result, usage))
		jobsTestOK(t, db.FinishReceipt(id, result, usage))
		result.Delivery = "failed"
		if db.RestoreReceipt(task, result, usage) == nil {
			t.Fatal("overwrote a delivered receipt")
		}
	}
	rows, err := db.Tasks()
	jobsTestOK(t, err)
	if len(rows) != 2 || rows[0].State != "succeeded" || rows[1].Delivery != "delivered" {
		t.Fatal("wrong restored results")
	}
}
