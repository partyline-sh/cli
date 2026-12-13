package main

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// How a task reaches the session started for it. The task is left on the session's own pane, as a
// pane option in partyline's tmux server: it is in no file, on no command line and in no
// environment, and it goes when the pane does. The watcher (watcher_tick.go) types it, as
// literal keys, when all of this holds:
//
//   - the task is younger than dispatchWait (a task left through a laptop's sleep is dropped);
//   - the pane still runs the process the box started (its pid and start time, recorded when the
//     tab was opened, as the backlog's own session does): a relaunched pane gets nothing;
//   - its prompt is idle and empty. Text the person typed there is never typed over: the task
//     waits, and the menu says so.
//
// Unlike a chat wake (wakePane), it is typed whether or not the person is looking at the pane:
// they asked for this session and this task, and opening the new tab must not lose it. The
// option is cleared the moment the keys are typed, before ⏎, so a task is never typed twice;
// a task typed but not submitted is said in a notice.

const (
	dispatchPaneOption = "@ptln_dispatch"
	dispatchHeldOption = "@ptln_dispatch_held" // set while the prompt has the person's text in it
	dispatchWait       = 2 * time.Minute
)

// dispatchPending is a task waiting to be typed, and the process it is for.
type dispatchPending struct {
	Prompt  string    `json:"prompt"`
	Label   string    `json:"label,omitempty"`
	At      time.Time `json:"at"`
	PID     int       `json:"pid"`
	Started string    `json:"started"`
}

// encode is the option's value: base64, so no character of the task is tmux's to read.
func (p dispatchPending) encode() string {
	b, _ := json.Marshal(p)
	return base64.StdEncoding.EncodeToString(b)
}

// decodeDispatch reads the option back, and holds it to what the box itself allows: one line, no
// control characters, at most dispatchPromptMax characters. Anything else is not a task.
func decodeDispatch(v string) (dispatchPending, bool) {
	var p dispatchPending
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return p, false
	}
	p.Prompt, p.Label = strings.TrimSpace(dispatchText(p.Prompt)), termSafe(p.Label)
	if p.Prompt == "" || len([]rune(p.Prompt)) > dispatchPromptMax || p.At.IsZero() {
		return p, false
	}
	return p, true
}

// paneOptions is each pane's value of a pane option, for the panes that have one.
func paneOptions(option string) map[string]string {
	out, err := tmuxCmd("list-panes", "-a", "-F", "#{pane_id}\t#{"+option+"}").Output()
	if err != nil {
		return nil
	}
	panes := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if pane, value, ok := strings.Cut(line, "\t"); ok && strings.TrimSpace(value) != "" {
			panes[pane] = value
		}
	}
	return panes
}

// The seams a test stands in for.
var (
	dispatchWaiting = func() map[string]string { return paneOptions(dispatchPaneOption) }
	dispatchHeld    = func() map[string]string { return paneOptions(dispatchHeldOption) }
	dispatchDrop    = func(pane string) {
		_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, dispatchPaneOption).Run()
		_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, dispatchHeldOption).Run()
	}
	// dispatchHold marks, or unmarks, a pane whose task waits on text in its prompt.
	dispatchHold = func(pane string, held bool) {
		if held {
			_ = tmuxCmd("set-option", "-p", "-t", pane, dispatchHeldOption, "1").Run()
		} else {
			_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, dispatchHeldOption).Run()
		}
	}
	// dispatchProc is the pane's process: its pid and when it started.
	dispatchProc = func(pane string) (int, string) {
		out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
		pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || pid <= 0 {
			return 0, ""
		}
		return pid, processStarted(pid)
	}
	dispatchReady  = paneIdleEmpty
	dispatchKeys   = func(args ...string) error { return tmuxCmd(args...).Run() }
	dispatchNotice = postNotice
	dispatchPause  = 300 * time.Millisecond // between the keys and ⏎
	dispatchSettle = 1500 * time.Millisecond
)

// dispatchDeliverTick is the watcher's step: type each waiting task whose session is ready.
func dispatchDeliverTick() { dispatchDeliver(time.Now()) }

func dispatchDeliver(now time.Time) {
	for pane, value := range dispatchWaiting() {
		p, ok := decodeDispatch(value)
		if !ok {
			dispatchDrop(pane)
			continue
		}
		giveUp := func(why string) {
			dispatchDrop(pane)
			dispatchNotice("the task for " + p.Label + " was not typed into it: " + why + ". The session is open; type the task there.")
		}
		pid, started := dispatchProc(pane)
		switch {
		case now.Sub(p.At) > dispatchWait: // asked before anything is typed
			giveUp("its prompt was not ready within " + dispatchWait.String())
		case p.PID <= 0 || pid != p.PID || started == "" || started != p.Started:
			giveUp("its tab no longer runs the session the task was for")
		default:
			ready, why := dispatchReady(pane)
			dispatchHold(pane, !ready && why == paneTypedWhy)
			if ready {
				dispatchTypeTask(pane, p)
			}
		}
	}
}

// dispatchTypeTask types the task and submits it. Once the keys are typed the task is done with,
// whatever happens to ⏎: it is said, never typed again.
func dispatchTypeTask(pane string, p dispatchPending) {
	if dispatchKeys(tmuxTypeKeys(pane, p.Prompt)...) != nil {
		return // nothing was typed: it waits for the next tick
	}
	dispatchDrop(pane)
	unsent := "the task for " + p.Label + " is typed in its prompt and was not submitted: press ⏎ there."
	time.Sleep(dispatchPause)
	if dispatchKeys("send-keys", "-t", pane, "Enter") != nil {
		dispatchNotice(unsent)
		return
	}
	time.Sleep(dispatchSettle)
	if _, why := dispatchReady(pane); why == paneTypedWhy {
		dispatchNotice(unsent)
	}
}
