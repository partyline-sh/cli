package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/remote"
)

const phoneBoundaryRule = " refused: this session is in a data boundary; inspect with ptln boundary ls"

// phoneReads is every way a phone reads or writes a pane, by name, with what each answered.
func phoneReads(t *testing.T, pane string) map[string]error {
	t.Helper()
	got := map[string]error{}
	rows, err := remoteSnapshot("sessions", "focus")
	got["session list"] = err
	listed := false
	for _, row := range rows.([]map[string]string) {
		listed = listed || row["pane"] == pane
		if row["folder"] != "" || row["started"] != "" {
			t.Fatalf("a session row carries a folder: %v", row)
		}
	}
	if err == nil && !listed {
		got["session list"] = remotePaneAccess(pane)
	}
	_, got["pane capture"] = remoteSnapshot(pane, "focus")
	got["transcript"] = remoteTopicAccess("transcript:" + pane)
	_, got["live screen"] = captureLiveScreen(pane)
	got["input"] = remoteGuardedWrite(pane, func() error { return nil })
	_, got["upload"] = remoteUploadIdentity(pane, "upload_begin")
	for _, kind := range []string{"terminal_history", "live_open", "resize", "session_close", "transcript_page"} {
		_, got[kind] = remoteRequestAccessAndRule(remote.Message{Type: kind, Pane: pane})
	}
	return got
}

// A session, loops and jobs are turned on for the phone and read; then the session's repository
// is declared a boundary. Every read asks again: nothing of it is returned afterwards, what was
// queued and not sealed is removed without a gap, and what was in flight keeps its bytes. The
// session outside the boundary is read as before throughout.
func TestBoundaryIsRecheckedOnEveryPhoneRead(t *testing.T) {
	tmuxTestServer(t, "ptln-boundary-phone")
	store, phone := remoteInputFixture(t) // chat, loops and jobs are on
	inside, outside := jobsTestRepo(t), jobsTestRepo(t)
	open := func(key, dir string) string {
		pane := openTagged(t, Spec{Engine: "codex", Key: key, Argv: []string{"sleep", "300"}, Dir: dir})
		if b, err := tmuxCmd("respawn-pane", "-k", "-c", dir, "-t", pane, "sleep", "300").CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
		return pane
	}
	in, out := open("in", inside), open("out", outside)
	// Saved conversations, loops (one waiting at a gate in each repository) and a job in each.
	standIn := standInEngine(t, "gemini")
	saved := func(id, dir string) aiSession {
		return aiSession{ID: id, Tool: "gemini", Title: id, Cwd: dir, resumeDir: dir, resumeArgv: standIn, LastActive: time.Now()}
	}
	saveLauncherCache([]aiSession{saved("saved-in", inside), saved("saved-out", outside)})
	chooseRemoteAccess(t, "codex:in", "codex:out", "gemini:saved-in", "gemini:saved-out")
	loops := map[string]*loopRun{}
	jobStore, err := jobs.DefaultStore()
	jobsTestOK(t, err)
	home, _ := filepath.Abs(filepath.Join(stateDir(), ".."))
	actions := newJobsActions(home, jobStore, nil)
	for name, repo := range map[string]string{"in": inside, "out": outside} {
		r := testLoopRun(t, repo)
		if err := r.set(loopAwaitYou, "waiting for approval", "waiting", nil); err != nil {
			t.Fatal(err)
		}
		loops[name] = r
		jobsTestOK(t, actions.Save(repo, jobsTestJob("news-"+name), jobsTestCoord()))
	}
	seq := 0
	ask := func(kind, pane string, data any) remote.Message {
		seq++
		return store.handle(phone, remote.Message{Type: kind, ID: "q" + string(rune('a'+seq)), Pane: pane, Data: data}, time.Now().Add(time.Duration(seq)*time.Second))
	}
	// aggregates is what the list views name, as one string to look in.
	aggregates := func() string {
		var all []any
		for _, topic := range []string{"board", "gates", "contractors", "jobs"} {
			data, err := remoteSnapshot(topic, "focus")
			if err != nil {
				t.Fatal(topic, err)
			}
			all = append(all, data)
		}
		all = append(all, ask("session_list", "", map[string]any{"offset": 0}).Data)
		raw, _ := json.Marshal(all)
		return string(raw)
	}

	for pane, name := range map[string]string{in: "in", out: "out"} {
		for read, err := range phoneReads(t, pane) {
			if err != nil {
				t.Fatalf("before the boundary, %s of the session %s: %v", read, name, err)
			}
		}
	}
	for _, want := range []string{loops["in"].ID, loops["out"].ID, "news-in", "news-out", "saved-in", "saved-out"} {
		if !strings.Contains(aggregates(), want) {
			t.Fatalf("before the boundary the phone's lists should name %s", want)
		}
	}
	mailbox := phoneBoundaryMailbox(t, inside, outside)
	// Both sessions are streaming to a connected phone when the boundary is declared.
	phoneAccessWire(t, phone)
	wire := func(messages ...remote.Message) (frames []map[string]any) {
		if raw := phoneWirePlain[phone](messages...); len(raw) > 0 {
			if err := json.Unmarshal(raw, &frames); err != nil {
				t.Fatal(err, string(raw))
			}
		}
		return frames
	}
	wire() // the handshake reply
	// Its screen is large and does not compress, so one snapshot is several pieces on the wire
	// and the later pieces are still waiting to be sent when the boundary is declared.
	if b, err := tmuxCmd("resize-window", "-t", windowOf(t, in), "-x", "400", "-y", "150").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	script := "import os,binascii,time;print(binascii.hexlify(os.urandom(28000)).decode());time.sleep(300)"
	if b, err := tmuxCmd("respawn-pane", "-k", "-c", inside, "-t", in, "python3", "-c", script).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if b, _ := tmuxCmd("capture-pane", "-p", "-t", in).Output(); len(b) > 50000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in screen not drawn")
		}
	}
	var waiting any
	for _, m := range wire(remote.Message{Type: "sub", ID: "a", Pane: in, Mode: "focus"}) {
		if m["type"] == "fragment" {
			waiting = m["id"]
		}
	}
	if waiting == nil {
		t.Fatal("fixture: the snapshot was not left waiting in pieces")
	}
	stamp := boundaryStamp()

	var said bytes.Buffer
	if err := boundaryCmd([]string{"add", inside, "--engines", "codex", "--models", "acme/secure-*"}, nil, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(said.String(), "Phone mailbox: 1 queued message removed for good (1 from inside a boundary, or from a conversation not turned on for the phone). 1 already sealed for sending (in flight) will still arrive.\n") {
		t.Fatalf("declaring the boundary said:\n%s", said.String())
	}
	if boundaryStamp() == stamp {
		t.Fatal("the channel's policy did not change, so open streams would not be decided again")
	}

	// The open stream ends with the rule, and nothing the session prints afterwards is sent.
	if b, err := tmuxCmd("respawn-pane", "-k", "-c", inside, "-t", in, "sh", "-c", "echo PRINTED-AFTER; sleep 300").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	ended := false
	for i := 0; i < 12; i++ {
		for _, m := range wire() {
			switch {
			case m["type"] == "sub_result" && m["pane"] == in:
				ended = m["status"] == "refused" && m["reason"] == "session "+in+phoneBoundaryRule
			case m["type"] == "fragment" && m["id"] == waiting:
				t.Fatal("a piece of its screen prepared before the declaration was sent after it")
			case m["pane"] == in && m["type"] == "out":
				t.Fatal("the session in the boundary was streamed after the declaration")
			case m["type"] == "sessions":
				if raw, _ := json.Marshal(m); strings.Contains(string(raw), `"`+in+`"`) {
					t.Fatalf("the session list sent to the phone still names the pane: %s", raw)
				}
			}
		}
	}
	if !ended {
		t.Error("the phone was not told its stream ended because of the boundary")
	}
	for read, err := range phoneReads(t, in) {
		if err == nil || !strings.HasSuffix(err.Error(), "session "+in+phoneBoundaryRule) || strings.Contains(err.Error(), inside) || strings.Contains(err.Error(), "codex:in") {
			t.Errorf("after the boundary, %s of the session inside it: %v", read, err)
		}
	}
	for read, err := range phoneReads(t, out) {
		if err != nil {
			t.Errorf("after the boundary, %s of the session outside it: %v", read, err)
		}
	}
	lists := aggregates()
	for _, gone := range []string{loops["in"].ID, "news-in", "saved-in", filepath.Base(inside)} {
		if strings.Contains(lists, gone) {
			t.Errorf("after the boundary the phone's lists still name %s", gone)
		}
	}
	for _, kept := range []string{loops["out"].ID, "news-out", "saved-out"} {
		if !strings.Contains(lists, kept) {
			t.Errorf("after the boundary the phone's lists lost %s", kept)
		}
	}
	// Asked for by name, each record of the boundary is refused with the rule alone.
	rows, err := remoteJobsReadRows()
	jobsTestOK(t, err)
	for _, row := range rows {
		status, reason, _ := remoteJobsDetail(remote.Message{Pane: remoteJobKey(row.Def.ID()), Data: map[string]any{}})
		if inBoundary := row.Repo == inside; inBoundary != (status == "refused") || inBoundary && reason != "jobs_detail"+phoneBoundaryRule {
			t.Errorf("job in %s: %s %q", row.Repo, status, reason)
		}
	}
	if r := ask("loop_detail", loops["in"].ID, nil); r.Status != "refused" || r.Reason != "loop_detail"+phoneBoundaryRule {
		t.Errorf("the loop inside: %+v", r)
	}
	if r := ask("loop_detail", loops["out"].ID, nil); r.Status != "ok" {
		t.Errorf("the loop outside: %+v", r)
	}
	if r := ask("session_open", "", map[string]string{"engine": "gemini", "key": "saved-in"}); r.Status != "refused" || r.Reason != "session_open"+phoneBoundaryRule {
		t.Errorf("opening the saved conversation inside: %+v", r)
	}
	if log := phoneRefusalLog(t); !strings.Contains(log, inside+" is in the boundary "+inside) {
		t.Errorf("the computer's log should say which boundary:\n%s", log)
	}
	mailbox()
}
