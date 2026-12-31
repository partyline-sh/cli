package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// The watcher works the tray's state out again when what it is made from changed, not on a clock.
// Working it out reads every engine's history, the screens of the open sessions and a dozen files
// of Partyline's own; looking at whether any of that changed is one tmux command for the panes and
// their screens and a stat of the files. The look is every stateSnapshotPoll; a change is worked
// out at most every stateSnapshotMinGap; and whatever happened, the state is worked out again
// every stateSnapshotRefresh, for what is not looked at: a running session's elapsed time, loops,
// limits.

var (
	stateSnapshotPoll    = 2 * time.Second
	stateSnapshotMinGap  = 4 * time.Second
	stateSnapshotRefresh = 15 * time.Second
)

// stateInputsFormat is each pane as the session rows are made from it.
const stateInputsFormat = "#{pane_id}\t#{window_id}\t#{window_index}\t#{window_name}\t#{window_active}#{pane_active}\t#{window_panes}\t#{pane_current_command}\t#{pane_current_path}\t#{@ptln_spec}\t#{@ptln_key}\t#{@ptln_rules}\t#{?@ptln_chat_dock,1,#{@ptln_feed}}\t#{@ptln_dispatch_held}"

// stateInputs is a key that differs whenever the snapshot may: the panes, what the screens of the
// agents that are read from their screens say they are doing, the histories in watch (the files
// the last snapshot's sessions were read from), and the files of Partyline's own the tray shows.
func stateInputs(watch []string) string {
	var b strings.Builder
	if out, err := tmuxCmd("list-panes", "-a", "-F", stateInputsFormat).Output(); err != nil {
		b.WriteString("no server\n")
	} else {
		b.Write(out)
		var read []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.Split(line, "\t")
			if len(f) < 9 {
				continue
			}
			engine := commandEngine(f[6])
			if sp, ok := decodePaneSpec(f[8]); ok {
				engine = sp.Engine
				if engine == "" && len(sp.Argv) > 0 {
					engine = filepath.Base(sp.Argv[0])
				}
			}
			if accountEnv(engine) != "" {
				read = append(read, f[0])
			}
		}
		// The state the screen shows, not the screen: a spinner or a clock that moves is no
		// change in what the tray says.
		screens := tmuxCaptureScreens(read)
		for _, p := range read {
			fmt.Fprintf(&b, "%s=%s\n", p, screenActivity(screenBottom(screens[p], 15)).State)
		}
	}
	now := time.Now()
	for _, path := range watch {
		if strings.HasSuffix(path, ".db") {
			fmt.Fprintf(&b, "%s %s\n", path, sqliteStoreSig(path))
			continue
		}
		sig, mtime := statSig(path)
		// A history counts as live for 45 s after it was written (collectSessions): its going quiet
		// is a change too.
		fmt.Fprintf(&b, "%s %s %t\n", path, sig, !mtime.IsZero() && now.Sub(mtime) < 45*time.Second)
	}
	for _, path := range stateInputFiles() {
		sig, _ := statSig(path)
		fmt.Fprintf(&b, "%s %s\n", path, sig)
	}
	return b.String()
}

// stateInputFiles are Partyline's own files the snapshot shows something of.
func stateInputFiles() []string {
	return []string{rateLimitNotePath(), updateCachePath(), boundariesPath(), settingsPath(), localPageRecordPath(),
		webBlockedPath(), filepath.Join(relayDir(), "phones.json"), filepath.Join(relayDir(), "relay.json")}
}

// statSig is a file's inode, size and mtime, "" when it is not there, and the mtime.
func statSig(path string) (string, time.Time) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", time.Time{}
	}
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = uint64(st.Ino)
	}
	return fmt.Sprintf("%d:%d:%d", ino, fi.Size(), fi.ModTime().UnixNano()), fi.ModTime()
}

// stateWatchedFiles are the histories the sessions open in panes were read from.
func stateWatchedFiles(items []tmuxMenuItem, all []aiSession) []string {
	byID := make(map[string]aiSession, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		if it.paneID == "" {
			continue
		}
		for _, id := range []string{it.nativeID, it.sessKey} {
			if s, ok := byID[id]; ok && id != "" && s.storePath != "" && !seen[s.storePath] {
				seen[s.storePath] = true
				out = append(out, s.storePath)
			}
		}
	}
	sort.Strings(out)
	return out
}
