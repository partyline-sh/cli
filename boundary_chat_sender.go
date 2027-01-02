package main

import (
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Which folder a chat message came from. A session's folder is the one partyline recorded for it
// when it started it (its pane's spec, else the folder the pane was started in), not the folder
// the posting command happened to run in: `cd /tmp && ptln chat send` is still that session's
// text. The command's own folder is used only for a sender partyline has no record of.

// chatSessionFolders maps each partyline pane's session key, and "pane:<id>", to the folder
// recorded for it. A variable so a test can stand in for tmux.
var chatSessionFolders = func() map[string]string {
	chatFoldersCache.Lock()
	defer chatFoldersCache.Unlock()
	if time.Since(chatFoldersCache.at) < time.Second {
		return chatFoldersCache.folders
	}
	out, _ := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F", "#{pane_id}\t#{@ptln_key}\t#{pane_start_path}\t#{@ptln_spec}").Output()
	folders := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) != 4 {
			continue
		}
		dir := f[2]
		if sp, ok := decodePaneSpec(f[3]); ok && sp.Dir != "" {
			dir = sp.Dir
		}
		if !filepath.IsAbs(dir) {
			continue
		}
		folders["pane:"+f[0]] = dir
		if f[1] != "" {
			folders[f[1]] = dir
		}
	}
	chatFoldersCache.at, chatFoldersCache.folders = time.Now(), folders
	return folders
}

var chatFoldersCache struct {
	sync.Mutex
	at      time.Time
	folders map[string]string
}

// chatRecordedFolder is the folder partyline recorded for the session with one of keys, or "".
func chatRecordedFolder(keys ...string) string {
	folders := chatSessionFolders()
	for _, k := range keys {
		if dir := folders[k]; k != "" && dir != "" {
			return dir
		}
	}
	return ""
}

// chatSenderInBoundary: the message's sender is a session whose recorded folder is in a boundary,
// or whose boundary cannot be answered, whatever folder the message itself records.
func chatSenderInBoundary(m chatMessage) bool {
	dir := chatRecordedFolder(m.From)
	if dir == "" {
		return false
	}
	b, err := boundaryForCached(dir)
	return b != nil || err != nil
}
