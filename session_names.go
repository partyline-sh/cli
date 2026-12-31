package main

import (
	"path/filepath"
	"strings"
	"time"
)

// The name a person gives a tab, kept where it outlives the tab.
//
// A tab's name lives in three places: its pane's Spec (Label, saved in the workspace file), its
// tmux window name (what the ribbon shows), and the session's sidecar entry in llms-meta.json
// (Name, which the launcher shows). Only the sidecar outlives everything else, so a name is
// written there under every key the session is known by: the key its tab was started under and
// its engine's own conversation id. A new Codex starts under a placeholder key and gets its
// conversation id later (chat_codex_claim.go); the name is carried to the id when that happens,
// and a restored tab takes its name from the sidecar before the Label saved with it.
//
// An engine's terminal-title escapes never rename a tab: every Partyline window is created with
// a name (-n), which turns tmux's automatic-rename off for it, and allow-rename is off in the
// conf (tmux_backend.go).

// setSessionName saves name under each non-empty key, "" clearing it.
func setSessionName(name string, keys ...string) {
	meta := loadLLMMeta()
	changed := false
	for _, k := range keys {
		if k == "" || meta[k].Name == name {
			continue
		}
		mt := meta[k]
		mt.Name = name
		meta[k] = mt
		changed = true
	}
	if changed {
		saveLLMMeta(meta)
	}
}

// carrySessionName gives to the name saved under from, when to has none of its own.
func carrySessionName(from, to string) {
	if from == "" || to == "" || from == to {
		return
	}
	meta := loadLLMMeta()
	if nm := meta[from].Name; nm != "" && meta[to].Name == "" {
		setSessionName(nm, to)
	}
}

// savedSessionName is the name saved under key, "" when none.
func savedSessionName(meta map[string]sessMeta, key string) string {
	if key == "" {
		return ""
	}
	return strings.TrimSpace(meta[key].Name)
}

// codexPaneThread is the conversation id of a Codex tab still under its launch placeholder: the
// earliest thread that started in the tab's folder within chatClaimWindow of its launch and that
// no other tab holds. The same pairing the chat's claim makes. "" when there is none.
func codexPaneThread(sp Spec, held map[string]bool) string {
	at, ok := codexPlaceholderLaunch(sp.Key)
	if !ok || len(sp.Argv) == 0 || filepath.Base(sp.Argv[0]) != "codex" {
		return ""
	}
	launch := time.Unix(0, at)
	best := codexThread{}
	for _, t := range chatCodexThreads(launch) {
		if held[t.ID] || !sameDir(sp.Dir, t.Cwd) || t.Started.Before(launch.Add(-chatClaimSkew)) || t.Started.After(launch.Add(chatClaimWindow)) {
			continue
		}
		if best.ID == "" || t.Started.Before(best.Started) {
			best = t
		}
	}
	return best.ID
}

// tmuxHeldKeys is every pane's @ptln_key on the server.
func tmuxHeldKeys() map[string]bool {
	held := map[string]bool{}
	out, err := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F", "#{@ptln_key}").Output()
	if err != nil {
		return held
	}
	for _, k := range strings.Fields(string(out)) {
		held[k] = true
	}
	return held
}
