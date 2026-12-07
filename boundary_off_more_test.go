package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// offChatRoom is a room with one member working inside the boundary and one outside it, both
// already members (a session can join before its repository becomes a boundary), and the panes
// they run in. here sets which of them the calling process is.
func offChatRoom(t *testing.T) (inside, outside string, here func(dir string)) {
	t.Helper()
	inside, outside = offFixture(t)
	if err := withChatLock(func(r *chatRoom) error {
		r.Members = []chatMember{{Key: "k-in", Name: "#1 claude", Engine: "claude"}, {Key: "k-out", Name: "#2 claude", Engine: "claude"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prevPanes, prevDirs := chatPanesNow, chatSelfDirs
	t.Cleanup(func() { chatPanesNow, chatSelfDirs = prevPanes, prevDirs })
	chatPanesNow = func() []chatPane {
		return []chatPane{{ID: "%1", Key: "k-in", Engine: "claude", Name: "#1 claude", Window: 1, Cwd: inside},
			{ID: "%2", Key: "k-out", Engine: "claude", Name: "#2 claude", Window: 2, Cwd: outside},
			{ID: "%3", Key: "k-new-in", Engine: "claude", Name: "#3 claude", Window: 3, Cwd: filepath.Join(inside, "sub")},
			{ID: "%4", Key: "k-new-out", Engine: "claude", Name: "#4 claude", Window: 4, Cwd: outside}}
	}
	return inside, outside, func(dir string) { chatSelfDirs = func() []string { return []string{dir} } }
}

func offChatAdd(t *testing.T) {
	inside, _, _ := offChatRoom(t)
	sub := filepath.Join(inside, "sub")
	want := "not adding #3 claude to the chat: " + sub + " is in the boundary " + inside + ", and chat is off inside a boundary. `ptln boundary check " + sub + "` shows the boundary\n#4 claude added"
	if got := chatAdd([]string{"3", "4"}); got != want {
		t.Fatalf("add:\n got %s\nwant %s", got, want)
	}
	if room := loadChatRoom(); room.member("k-new-in") != nil || room.member("k-new-out") == nil {
		t.Fatalf("members: %+v", room.Members)
	}
}

func offChatSend(t *testing.T) {
	inside, outside, here := offChatRoom(t)
	here(inside)
	wantErr(t, "send from a boundary", chatSendFrom([]string{"k-in"}, "the schema is in db/schema.sql"), offRule("sending to the chat", inside, "chat"))
	if msgs := readChat(); len(msgs) != 0 {
		t.Fatalf("a session in a boundary posted: %+v", msgs)
	}
	here(outside)
	if err := chatSendFrom([]string{"k-out"}, "the build is green"); err != nil {
		t.Fatal(err)
	}
	if msgs := readChat(); len(msgs) != 1 || msgs[0].From != "k-out" || msgs[0].Text != "the build is green" {
		t.Fatalf("a session outside a boundary: %+v", msgs)
	}
}

func offChatDeliver(t *testing.T) {
	inside, outside, here := offChatRoom(t)
	post(t, chatMessage{From: "you", Name: "you", Text: "which runtime should the pilot use?"})
	here(inside)
	if got := chatReadFor([]string{"k-in"}); got != offRule("delivering chat messages to this session", inside, "chat")+"\n" {
		t.Fatalf("read in a boundary: %q", got)
	}
	if got := stop(t, "k-in", listening); got != "" {
		t.Fatalf("the Stop hook handed a session in a boundary: %q", got)
	}
	room := loadChatRoom()
	if m := room.member("k-in"); m.Read != 0 || m.Answering {
		t.Fatalf("a session in a boundary was marked as having read: %+v", m)
	}
	// The waker types nothing into it either, and says why in the room's status.
	var woken []string
	why := map[string]string{}
	prevWake := wakePaneNow
	wakePaneNow = func(pane, _ string) error { woken = append(woken, pane); return nil }
	defer func() { wakePaneNow = prevWake }()
	chatWakeIdle(map[string]time.Time{}, func(key, reason string, drop bool) { why[key] = reason })
	if len(woken) != 1 || woken[0] != "%2" || why["k-in"] != "it is in a data boundary, where chat is off" {
		t.Fatalf("woken %v, reasons %v", woken, why)
	}
	here(outside)
	if got := chatReadFor([]string{"k-out"}); !strings.Contains(got, "which runtime should the pilot use?") {
		t.Fatalf("read outside a boundary: %q", got)
	}
}

func offSlack(t *testing.T) {
	inside, outside := offFixture(t)
	deliver := func(repo string, manual bool) (error, string, string, int) {
		r, run, messages := notifyFixture(t, "")
		dir := r.store.Dir(run.JobID, run.ID)
		jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "launch.json"), jobsLaunch{Repo: repo}))
		err := r.deliverNotification(context.Background(), run.ID, manual)
		got, e := r.store.Get(run.JobID, run.ID)
		jobsTestOK(t, e)
		return err, got.Notify.Status, got.Notify.Reason, len(*messages)
	}
	want := offRule("posting this run's result to Slack", inside, "Slack delivery")
	if err, status, reason, posted := deliver(inside, false); err != nil || status != "skipped" || reason != want || posted != 0 {
		t.Fatalf("a run in a boundary: %v, %s, %q, %d posted", err, status, reason, posted)
	}
	// Asked for by hand, the person is told why nothing was posted.
	if err, status, _, posted := deliver(inside, true); err == nil || err.Error() != want || status != "skipped" || posted != 0 {
		t.Fatalf("a manual delivery in a boundary: %v, %s, %d posted", err, status, posted)
	}
	if err, status, _, posted := deliver(outside, false); err != nil || status != "delivered" || posted != 1 {
		t.Fatalf("a run outside a boundary: %v, %s, %d posted", err, status, posted)
	}
}

func offPhone(t *testing.T) {
	inside, outside := offFixture(t)
	saveLauncherCache([]aiSession{{Tool: "claude", ID: "in-1", Cwd: filepath.Join(inside, "sub")}, {Tool: "claude", ID: "out-1", Cwd: outside}})
	sub := filepath.Join(inside, "sub")
	err := remoteAccess([]string{"on", "claude:in-1"}, io.Discard)
	wantErr(t, "turning on a session in a boundary", err, "phone access for claude:in-1: "+sub+" is in the boundary "+inside+", and the phone is off inside a boundary. `ptln boundary check "+sub+"` shows the boundary")
	// What a phone would be sent names the rule only: no id, no folder.
	wantErr(t, "the same refusal, as a phone gets it", remoteIncludeCreated("claude:in-1"), "phone access refused: this session is in a data boundary; inspect with ptln boundary ls")
	// A session nothing is recorded about cannot be said to be outside every boundary.
	err = remoteAccess([]string{"on", "claude:nobody"}, io.Discard)
	wantErr(t, "turning on an unknown session", err, "phone access for claude:nobody: the folder it works in is not recorded, so whether it is in a boundary is unknown. `ptln boundary ls` lists the boundaries")
	if err := remoteAccess([]string{"on", "claude:out-1"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if s, _ := loadSettings(); len(s.RemoteIncluded) != 1 || s.RemoteIncluded[0] != "claude:out-1" {
		t.Fatalf("included: %v", s.RemoteIncluded)
	}
}
