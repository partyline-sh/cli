package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// A claude session started on an alias (--model large) records the full id the alias resolved
// to, which the boundary's patterns may not match although the boundary allows the alias. The
// engine code has no table of what an alias resolves to, so the resolution is learned: the first
// full id seen for a session partyline started on an allowed alias is taken as that alias's
// resolution, for that session only, and only when the id contains the alias's word. A later,
// different id is decided by the patterns alone, so the alias never widens to another model.
//
// The resolutions are kept in boundary-alias.json: the session (engine, key, pane, alias and
// boundary) to the id first seen.

var claudeAliasForm = regexp.MustCompile(`^[a-z]+(\[[0-9a-z]+\])?$`) // a bare word, as claude's aliases are

var boundaryAliasMu sync.Mutex

func boundaryAliasPath() string { return filepath.Join(stateDir(), "boundary-alias.json") }

// boundaryAliasResolves: model, seen for the session it, is the resolution of the alias it was
// launched on, which b allows.
func boundaryAliasResolves(it tmuxMenuItem, b *boundary, model string) bool {
	alias := it.launchModel
	word, _, _ := strings.Cut(alias, "[")
	if it.engine != "claude" || !claudeAliasForm.MatchString(alias) || !b.allowsModel(alias) || !strings.Contains(model, word) {
		return false
	}
	key := strings.Join([]string{it.engine, it.sessKey, it.paneID, alias, b.Path}, "\x00")
	boundaryAliasMu.Lock()
	defer boundaryAliasMu.Unlock()
	seen := map[string]string{}
	if data, err := os.ReadFile(boundaryAliasPath()); err == nil && json.Unmarshal(data, &seen) != nil {
		return false // a record that cannot be read cannot say this is the first id
	}
	if first, ok := seen[key]; ok {
		return first == model
	}
	seen[key] = model
	data, err := json.Marshal(seen)
	return err == nil && relayPrivateFile(boundaryAliasPath(), data) == nil
}
