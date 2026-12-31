package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// `ptln loop backlog listen`: how an idle Claude session hears that one of its backlog items was
// started by the board or the watcher. No hook fires while a session waits for input, and nothing
// types into a Claude pane; the session keeps this running as a background task, as it keeps
// `ptln loop listen <id>` for a loop and `ptln chat listen` for the chat, and its exit is what
// wakes the session. The notice it waits for is the one such a start already posts: the message
// in the started run's inbox (backlogAnnounce), read with the same poll `loop listen` uses.

// backlogListenEvery is the poll, the one `ptln loop listen` uses.
var backlogListenEvery = 2 * time.Second

// backlogStartMark is the file in a run's directory that says the run was started from the backlog
// for its session, by something that was not that session.
const backlogStartMark = "backlog-start"

// backlogListen waits until a backlog item bound to this session has been started for it and that
// has not been read, prints what the session is to do, and returns. It refuses a caller that is
// no engine session.
func backlogListen(out io.Writer) error {
	keys := chatSelfKeys("")
	pid, _ := engineAncestor()
	if len(keys) == 0 || pid == 0 {
		return fmt.Errorf("run `ptln loop backlog listen` from a claude, codex or gemini session running in partyline: this process is not one, so no backlog item can be started for it")
	}
	defer backlogListenerMark(keys)()
	for {
		if text := backlogStartedFor(keys); text != "" {
			fmt.Fprint(out, text)
			return nil
		}
		if syscall.Kill(pid, 0) != nil {
			return nil // its session is gone
		}
		time.Sleep(backlogListenEvery)
	}
}

// backlogStartedFor is the unread notice of a loop started from the backlog for the session with
// keys, with what to run next; "" when there is none. Reading it marks it delivered, as any
// delivery of a run's messages does.
func backlogStartedFor(keys []string) string {
	for _, r := range loopRuns() {
		if !slices.ContainsFunc(r.Session, func(k string) bool { return k != "" && slices.Contains(keys, k) }) {
			continue
		}
		if _, err := os.Stat(loopFile(r.ID, backlogStartMark)); err != nil || !loopPending(r.ID) {
			continue
		}
		d := loopDelivery(r)
		if d == "" {
			continue
		}
		return fmt.Sprintf("%s\n\nNext: run `ptln loop listen %s` in the background, and `ptln loop backlog listen` again for the item after this one.\n", d, r.ID)
	}
	return ""
}

func backlogListenerPath(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(loopsDir(), "backlog-listen", hex.EncodeToString(sum[:8])+".pid")
}

// backlogListenerMark records that this process listens for the session with keys, under each of
// its identities, and returns what removes the record.
func backlogListenerMark(keys []string) func() {
	me := strconv.Itoa(os.Getpid())
	for _, k := range keys {
		_ = os.MkdirAll(filepath.Dir(backlogListenerPath(k)), 0o700)
		_ = os.WriteFile(backlogListenerPath(k), []byte(me), 0o600)
	}
	return func() {
		for _, k := range keys {
			if b, _ := os.ReadFile(backlogListenerPath(k)); string(b) == me {
				_ = os.Remove(backlogListenerPath(k))
			}
		}
	}
}

// backlogListening: a `ptln loop backlog listen` is running for the session with any of keys.
func backlogListening(keys []string) bool {
	for _, k := range keys {
		b, err := os.ReadFile(backlogListenerPath(k))
		if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 && syscall.Kill(pid, 0) == nil {
			return true
		}
	}
	return false
}

// backlogListenAdvice ends what `add` and `edit --brief` print when they bind an item to a Claude
// session, worded as loopAdvice words it for a loop. A codex session is woken when idle instead.
const backlogListenAdvice = "Run `ptln loop backlog listen` in the background: it exits when this item is started for you, with what to run next."

// backlogListenNudge is the Stop hook's reminder, at most every backlogNudgeEvery.
const backlogListenNudge = "[partyline backlog] %d backlog item(s) bound to this session wait in a repository that starts its next item by itself, and nothing here is listening for that while you are idle. " +
	"Run `ptln loop backlog listen` with the Bash tool using run_in_background: true, then stop."

const backlogNudgeEvery = 10 * time.Minute

// backlogStopReason is for the Stop hook (chat-hook, after a loop's own messages): a Claude session
// with bound backlog items waiting in a repository with the automatic start on, and no backlog
// listener among its running background tasks, is asked to start one. "" otherwise.
func backlogStopReason(keys []string, in chatStopInput, now time.Time) string {
	if in.StopHookActive || len(keys) == 0 {
		return ""
	}
	for _, t := range in.BackgroundTasks {
		if t.Status == "running" && strings.Contains(t.Command, "backlog listen") {
			return ""
		}
	}
	b, err := loadBacklog()
	if err != nil || len(b.Auto) == 0 {
		return ""
	}
	waiting, key := 0, ""
	for _, it := range b.Items {
		if it.Kind == backlogIdea || it.Session == nil || it.Session.Engine != "claude" || !b.Auto[it.Repo] || it.Reason != "" || it.Status != "" {
			continue
		}
		if i := slices.IndexFunc(it.Session.Keys, func(k string) bool { return k != "" && slices.Contains(keys, k) }); i >= 0 {
			waiting, key = waiting+1, it.Session.Keys[i]
		}
	}
	if waiting == 0 {
		return ""
	}
	nudged := strings.TrimSuffix(backlogListenerPath(key), ".pid") + ".nudged"
	if st, err := os.Stat(nudged); err == nil && now.Sub(st.ModTime()) < backlogNudgeEvery && !now.Before(st.ModTime()) {
		return ""
	}
	_ = os.MkdirAll(filepath.Dir(nudged), 0o700)
	_ = os.WriteFile(nudged, nil, 0o600)
	_ = os.Chtimes(nudged, now, now)
	return fmt.Sprintf(backlogListenNudge, waiting)
}
