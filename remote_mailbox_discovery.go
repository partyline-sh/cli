package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"sync"
)

var mailboxDiscovery = struct {
	sync.Mutex
	files map[string]mailboxDiscoveryEntry
}{files: make(map[string]mailboxDiscoveryEntry)}

type mailboxDiscoveryEntry struct {
	info os.FileInfo
	id   string
}

// Retain metadata only. Replaced or changed rollouts are probed again.
func mailboxCodexID(path string, info os.FileInfo) string {
	id, _ := mailboxCodexProbe(path, info)
	return id
}

func mailboxCodexProbe(path string, info os.FileInfo) (string, error) {
	mailboxDiscovery.Lock()
	defer mailboxDiscovery.Unlock()
	if entry, ok := mailboxDiscovery.files[path]; ok && os.SameFile(info, entry.info) && info.Size() == entry.info.Size() && info.ModTime().Equal(entry.info.ModTime()) {
		return entry.id, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("mailbox: session metadata unavailable")
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	if !sc.Scan() {
		return "", errors.New("mailbox: session metadata unavailable")
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID     string          `json:"id"`
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(sc.Bytes(), &meta) != nil || meta.Type != "session_meta" {
		return "", errors.New("mailbox: session metadata unavailable")
	}
	var source string
	id := ""
	if json.Unmarshal(meta.Payload.Source, &source) == nil && (source == "cli" || source == "vscode" || source == "exec") {
		id = meta.Payload.ID
		if id == "" {
			return "", errors.New("mailbox: session metadata unavailable")
		}
	}
	mailboxDiscovery.files[path] = mailboxDiscoveryEntry{info, id}
	return id, nil
}
