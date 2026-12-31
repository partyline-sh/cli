package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeDelivery stands in for the tmux server the watcher types into.
type fakeDelivery struct {
	waiting map[string]string
	procs   map[string]int    // pane → the pid running in it now
	ready   map[string]string // pane → why its prompt is not ready; absent means idle and empty
	keys    []string          // every send-keys, joined
	failKey string            // a key send that fails ("Enter")
	dropped []string
	held    map[string]bool
	notices []string
	afterOp func(op string) // called after each key send
}

const fixStarted = "Mon Dec  7 10:00:00 2026"

func withFakeDelivery(t *testing.T) *fakeDelivery {
	t.Helper()
	f := &fakeDelivery{waiting: map[string]string{}, procs: map[string]int{}, ready: map[string]string{}, held: map[string]bool{}}
	w, d, h, p, r, k, n, pa, se := dispatchWaiting, dispatchDrop, dispatchHold, dispatchProc, dispatchReady, dispatchKeys, dispatchNotice, dispatchPause, dispatchSettle
	t.Cleanup(func() {
		dispatchWaiting, dispatchDrop, dispatchHold, dispatchProc, dispatchReady, dispatchKeys, dispatchNotice, dispatchPause, dispatchSettle = w, d, h, p, r, k, n, pa, se
	})
	dispatchPause, dispatchSettle = 0, 0
	dispatchWaiting = func() map[string]string {
		out := map[string]string{}
		for k, v := range f.waiting {
			out[k] = v
		}
		return out
	}
	dispatchDrop = func(pane string) { f.dropped = append(f.dropped, pane); delete(f.waiting, pane); delete(f.held, pane) }
	dispatchHold = func(pane string, held bool) { f.held[pane] = held }
	dispatchProc = func(pane string) (int, string) { return f.procs[pane], fixStarted }
	dispatchReady = func(pane string) (bool, string) { why, not := f.ready[pane]; return !not, why }
	dispatchNotice = func(text string) { f.notices = append(f.notices, text) }
	dispatchKeys = func(args ...string) error {
		op := strings.Join(args, " ")
		if f.failKey != "" && strings.HasSuffix(op, f.failKey) {
			return errors.New("tmux refused")
		}
		f.keys = append(f.keys, op)
		if f.afterOp != nil {
			f.afterOp(op)
		}
		return nil
	}
	return f
}

func (f *fakeDelivery) leave(pane, prompt string, age time.Duration, now time.Time) {
	f.procs[pane] = 100
	f.waiting[pane] = dispatchPending{Prompt: prompt, Label: "claude", At: now.Add(-age), PID: 100, Started: fixStarted}.encode()
}

// The watcher types a task into its session once the prompt is idle and empty, whether or not
// anyone is looking at the pane, as literal keys and then ⏎; the task is cleared as soon as the
// keys are typed, so a second tick types nothing.
func TestDispatchDeliverTypesOnce(t *testing.T) {
	f, now := withFakeDelivery(t), time.Now()
	f.leave("%1", dispatchTask, 5*time.Second, now)
	var waitingAtEnter int
	f.afterOp = func(op string) {
		if strings.HasSuffix(op, "Enter") {
			waitingAtEnter = len(f.waiting)
		}
	}
	dispatchDeliver(now)
	dispatchDeliver(now)
	want := []string{"send-keys -t %1 -l -- " + strings.TrimSuffix(dispatchTask, ";") + ` \;`, "send-keys -t %1 Enter"}
	if !reflect.DeepEqual(f.keys, want) {
		t.Errorf("keys %q\nwant %q", f.keys, want)
	}
	if waitingAtEnter != 0 || len(f.waiting) != 0 || len(f.notices) != 0 {
		t.Errorf("the task was still waiting when ⏎ was sent (%d), or after (%d); notices %q", waitingAtEnter, len(f.waiting), f.notices)
	}
}

// ⏎ that is not sent, or a task still in the prompt afterwards, is said and never typed again.
func TestDispatchDeliverTypedButNotSubmitted(t *testing.T) {
	f, now := withFakeDelivery(t), time.Now()
	f.leave("%1", "add tests", time.Second, now)
	f.failKey = "Enter"
	dispatchDeliver(now)
	f.failKey = ""
	dispatchDeliver(now)
	if len(f.keys) != 1 || len(f.waiting) != 0 || len(f.notices) != 1 || !strings.Contains(f.notices[0], "typed in its prompt and was not submitted") {
		t.Errorf("keys %q waiting %d notices %q", f.keys, len(f.waiting), f.notices)
	}
	f, now = withFakeDelivery(t), time.Now()
	f.leave("%1", "add tests", time.Second, now)
	f.afterOp = func(op string) {
		if strings.HasSuffix(op, "Enter") {
			f.ready["%1"] = paneTypedWhy // the box still holds it
		}
	}
	dispatchDeliver(now)
	if len(f.keys) != 2 || len(f.notices) != 1 || len(f.waiting) != 0 {
		t.Errorf("still in the box: keys %q notices %q", f.keys, f.notices)
	}
}

// Text the person typed in the new session's prompt is never typed over: the task waits and the
// pane is marked, for the menu to say so; once the prompt is empty it is typed and the mark goes.
func TestDispatchDeliverWaitsOnTypedText(t *testing.T) {
	f, now := withFakeDelivery(t), time.Now()
	f.leave("%1", "add tests", time.Second, now)
	f.ready["%1"] = paneTypedWhy
	dispatchDeliver(now)
	if len(f.keys) != 0 || !f.held["%1"] || len(f.waiting) != 1 {
		t.Fatalf("typed over the person's text: keys %q held %v", f.keys, f.held)
	}
	items := []tmuxMenuItem{{paneID: "%1", num: "7", label: "claude"}}
	if note := menuTaskHeld(items, menuStatuses{"%1": {taskHeld: true}}); !strings.Contains(note, "task waiting: the prompt of #7 claude has text in it") {
		t.Errorf("the menu's notice: %q", note)
	}
	m := newMenuModel(items, "%1", menuActions{})
	if nm, _ := m.update(menuStatuses{"%1": {taskHeld: true}}); !strings.HasPrefix(nm.(menuModel).note, "task waiting:") {
		t.Errorf("the menu does not say a task is waiting: %q", nm.(menuModel).note)
	}
	f.ready["%1"] = "it is working" // not ready, and not the person's text: no mark
	dispatchDeliver(now)
	if f.held["%1"] || len(f.keys) != 0 {
		t.Errorf("a working session is marked as holding typed text")
	}
	delete(f.ready, "%1")
	dispatchDeliver(now)
	if len(f.keys) != 2 || len(f.waiting) != 0 {
		t.Errorf("not typed once the prompt was empty: %q", f.keys)
	}
}

// A task is dropped, with a notice and with nothing typed, when it is older than the wait (asked
// before typing: a laptop that slept), and when the pane no longer runs the process it was for.
func TestDispatchDeliverDropsOldAndRelaunched(t *testing.T) {
	f, now := withFakeDelivery(t), time.Now()
	f.leave("%1", "slept through", 3*time.Hour, now)
	f.leave("%2", "for the first process", time.Second, now)
	f.procs["%2"] = 999 // respawned
	f.waiting["%3"] = "not a task"
	dispatchDeliver(now)
	if len(f.keys) != 0 || len(f.waiting) != 0 || len(f.notices) != 2 {
		t.Fatalf("keys %q waiting %v notices %q", f.keys, f.waiting, f.notices)
	}
	all := strings.Join(f.notices, "\n")
	if !strings.Contains(all, "was not ready within 2m0s") || !strings.Contains(all, "no longer runs the session the task was for") || strings.Contains(all, "slept through") {
		t.Errorf("notices %q", f.notices)
	}
}

// The option is held to what the box allows when it is read back: control characters go, and a
// value longer than a task can be is not a task.
func TestDecodeDispatchHoldsTheLimits(t *testing.T) {
	raw := func(prompt string) string {
		b, _ := json.Marshal(map[string]any{"prompt": prompt, "label": "a\x1b[2Jb", "at": "2026-12-07T10:00:00Z", "pid": 1, "started": "x"})
		return base64.StdEncoding.EncodeToString(b)
	}
	if p, ok := decodeDispatch(raw("one\ntwo\x1b[2J")); !ok || p.Prompt != "one two [2J" || p.Label != "a[2Jb" {
		t.Errorf("control characters kept: %q %q ok=%v", p.Prompt, p.Label, ok)
	}
	if _, ok := decodeDispatch(raw(strings.Repeat("x", dispatchPromptMax+1))); ok {
		t.Error("a value longer than a task was taken")
	}
	if _, ok := decodeDispatch(raw(" \n ")); ok {
		t.Error("an empty task was taken")
	}
}

// What tmux is given for a line, and, on a tmux server of the test's own, what is typed: a line
// keeps a "-" at its start and every ";" and "\" at its end.
func TestTmuxTypeKeysLiteral(t *testing.T) {
	for line, want := range map[string][]string{
		"plain":  {"plain"},
		"-x":     {"-x"},
		"a; b":   {"a; b"},
		"end;":   {"end", `\;`},
		`end\;`:  {`end\`, `\;`},
		`end\;;`: {`end\`, `\;`, `\;`},
		";":      {`\;`},
	} {
		if got := tmuxTypeKeys("%1", line); !reflect.DeepEqual(got, append([]string{"send-keys", "-t", "%1", "-l", "--"}, want...)) {
			t.Errorf("%q: %q", line, got)
		}
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux here")
	}
	// A short path: a unix socket's is limited, and the test's temporary folder is deep.
	dir, err := os.MkdirTemp("/tmp", "ptln-keys")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock, out := filepath.Join(dir, "s"), filepath.Join(dir, "out")
	tmux := func(args ...string) error {
		return exec.Command("tmux", append([]string{"-S", sock, "-f", "/dev/null"}, args...)...).Run()
	}
	lines := []string{`-fix "it"; rm -rf $(HOME) && echo 'x'\;`, `two;;`, `three\`, `#{pane_id} four`}
	if err := tmux("new-session", "-d", "-x", "200", "-y", "20", "cat > "+out); err != nil {
		t.Skipf("no tmux server could be started: %v", err)
	}
	t.Cleanup(func() { _ = tmux("kill-server") })
	time.Sleep(300 * time.Millisecond)
	for _, line := range lines {
		if err := tmux(tmuxTypeKeys("0", line)...); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		_ = tmux("send-keys", "-t", "0", "Enter")
	}
	_ = tmux("send-keys", "-t", "0", "C-d")
	var got string
	for range 40 {
		b, _ := os.ReadFile(out)
		if got = string(b); strings.Count(got, "\n") >= len(lines) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got != strings.Join(lines, "\n")+"\n" {
		t.Errorf("typed %q\nwant  %q", got, strings.Join(lines, "\n")+"\n")
	}
}
