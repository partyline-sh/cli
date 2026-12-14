package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// The phone sends identities only. Commands and directories always come from the
// host's launcher index, never from client-supplied argv or filesystem paths.
type remoteSavedSession struct {
	Key         string `json:"key"`
	Engine      string `json:"engine"`
	Title       string `json:"title"`
	Project     string `json:"project"`
	UpdatedAt   string `json:"updatedAt"`
	Pane        string `json:"pane,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
}
type remoteSavedPage struct {
	Sessions   []remoteSavedSession `json:"sessions"`
	Total      int                  `json:"total"`
	NextOffset *int                 `json:"nextOffset,omitempty"`
}

var remoteSessionPane = regexp.MustCompile(`^%[0-9]+$`)

func remoteSessionControl(phone string, m remote.Message, now time.Time) (string, string, any) {
	if err := remoteRequestAccess(m); err != nil {
		return "refused", remoteLogRefusal(phone, err).Error(), nil
	}
	var req struct {
		Query  string `json:"query"`
		Offset int    `json:"offset"`
		Engine string `json:"engine"`
		Key    string `json:"key"`
	}
	raw, err := json.Marshal(m.Data)
	if err != nil || len(raw) > 2048 || json.Unmarshal(raw, &req) != nil || len(req.Query) > 256 || len(req.Key) > 256 || len(req.Engine) > 32 {
		return "refused", "Invalid session request", nil
	}
	if m.Type == "session_close" {
		// A stale phone may still show a pane that was closed/replaced. Verify the
		// stable session key immediately before killing only that exact pane.
		sp, ok := remoteManagedSession(m.Pane, req.Key)
		if !ok {
			return "refused", "Session changed or is no longer open; refresh the sessions list", nil
		}
		if err = remoteControlAudit(phone, "session_close", sp.Key, "", "", now); err == nil {
			err = tmuxCmd("kill-pane", "-t", m.Pane).Run()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "remote session close failed:", err)
			return "refused", "Could not close session; refresh and try again", nil
		}
		saveWorkspace(tmuxWorkspaceSpecs())
		return "ok", "", map[string]string{"pane": m.Pane, "key": sp.Key}
	}
	if m.Pane != "" {
		return "refused", "No pane accepted for this request", nil
	}
	all, _, ok := loadLauncherSnapshot()
	if !ok {
		return "refused", "Session index is still loading on this computer. Try again shortly.", nil
	}
	meta := loadLLMMeta()
	// Legacy metadata is keyed by bare id; collisions cannot identify its owner.
	owners := map[string]string{}
	ambiguous := map[string]bool{}
	for _, s := range all {
		if previous := owners[s.ID]; previous != "" && previous != s.Tool {
			ambiguous[s.ID] = true
		}
		owners[s.ID] = s.Tool
	}
	for id := range ambiguous {
		// An older snapshot may already have applied this bare-id override.
		for i := range all {
			if all[i].ID == id && meta[id].CwdOverride != "" && all[i].Cwd == meta[id].CwdOverride {
				all[i].Cwd, all[i].resumeDir = "", ""
			}
		}
		delete(meta, id)
	}
	applyCwdOverrides(all, meta)
	panes := remoteSessionPanes()
	if m.Type == "session_list" {
		if req.Offset < 0 {
			return "refused", "Invalid session offset", nil
		}
		page := remoteSavedPage{Sessions: []remoteSavedSession{}}
		q := strings.ToLower(strings.TrimSpace(req.Query))
		for _, s := range all {
			if isAgentSession(s) || s.Tool == "terminal" || remoteRequire(remoteConversationID(s.Tool, s.ID), "session_list") != nil || remoteSavedBoundary("session_list", s) != nil {
				continue
			}
			title := meta[s.ID].Name
			if title == "" {
				title = s.Title
			}
			if title == "" {
				title = s.ID
			}
			if !strings.Contains(strings.ToLower(title+" "+s.Cwd+" "+s.Tool), q) {
				continue
			}
			i := page.Total
			page.Total++
			if i < req.Offset || len(page.Sessions) >= 30 {
				continue
			}
			row := remoteSavedSession{Key: s.ID, Engine: s.Tool, Title: remoteSessionText(title, 160), Project: remoteSessionText(s.Cwd, 240), UpdatedAt: s.LastActive.UTC().Format(time.RFC3339), Pane: panes[remoteConversationID(s.Tool, s.ID)]}
			if row.Pane == "ambiguous" {
				row.Pane = ""
				row.Unavailable = errRemoteAmbiguous.Error()
			}
			if row.Pane == "" && row.Unavailable == "" {
				if e := remoteSessionReady(s); e != nil {
					row.Unavailable = e.Error()
				}
			}
			page.Sessions = append(page.Sessions, row)
		}
		if next := req.Offset + len(page.Sessions); next < page.Total {
			page.NextOffset = &next
		}
		if err := remoteDetailSize(page); err != nil {
			return "refused", err.Error(), nil
		}
		return "ok", "", page
	}
	if m.Type != "session_open" || req.Key == "" || req.Engine == "" {
		return "refused", "Invalid session action", nil
	}
	for _, s := range all {
		if s.ID != req.Key || s.Tool != req.Engine || isAgentSession(s) {
			continue
		}
		if p := panes[remoteConversationID(s.Tool, s.ID)]; p != "" {
			if p == "ambiguous" {
				return "refused", errRemoteAmbiguous.Error(), nil
			}
			return "ok", "", map[string]string{"pane": p}
		}
		if e := remoteSavedBoundary("session_open", s); e != nil {
			return "refused", remoteLogRefusal(phone, e).Error(), nil
		}
		if e := remoteSessionReady(s); e != nil {
			return "refused", e.Error(), nil
		}
		if err = remoteControlAudit(phone, "session_open", s.ID, "", "", now); err != nil {
			return "refused", "Could not record session open", nil
		}
		// Detached merge deduplicates against live panes without changing the console
		// being used by another phone or desktop client.
		// A tab an older Partyline tagged has no pane record: every request for its pane would be
		// refused, and the merge below would find it by its window's tags and hand it back as open.
		id := remoteConversationID(s.Tool, s.ID)
		legacy, _ := remoteAccessPanes()
		for _, p := range legacy {
			if p.legacy(id) {
				e := remoteRefuse("session_open", "no pane record", id+" is open in tab "+p.tab+", tagged by an older Partyline: run ptln remote access on "+id+" on the computer, or close and reopen the session")
				return "refused", remoteLogRefusal(phone, e).Error(), nil
			}
		}
		sp := launcherSpec(s, meta)
		// A pane is recorded by its spec's engine and key. An engine Partyline does not record
		// that way would be started and then refused on every request, so it is not started.
		if remoteConversationID(sp.Engine, sp.Key) != id {
			e := remoteRefuse("session_open", "no pane record", "Partyline cannot record a pane of this engine as "+id+", so the phone could not use it")
			return "refused", remoteLogRefusal(phone, e).Error(), nil
		}
		pane, e := tmuxMergePhone([]Spec{sp})
		if e != nil {
			fmt.Fprintln(os.Stderr, "remote session open failed:", e)
			return "refused", remoteOpenRefusal(e), nil
		}
		saveWorkspace(tmuxWorkspaceSpecs())
		if e := remotePaneAccess(pane); e != nil {
			return "refused", remoteLogRefusal(phone, e).Error(), nil
		}
		return "ok", "", map[string]string{"pane": pane}
	}
	return "refused", "Session is no longer in the index; refresh and try again", nil
}

// remoteOpenRefusal is what the phone is told when a session could not be opened. A session
// partyline refused to start (recorded on a model it cannot be put on) says why: that is the
// person's to fix, and "check the engine" would send them looking in the wrong place.
func remoteOpenRefusal(err error) string {
	if errors.Is(err, errRemoteAmbiguous) {
		return errRemoteAmbiguous.Error()
	}
	var refused launchRefusals
	if errors.As(err, &refused) {
		return remoteSessionText(refused.Error(), 400)
	}
	return "Could not open session; check the engine on the computer"
}

func remoteSessionText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
func remoteSessionReady(s aiSession) error {
	if len(s.resumeArgv) == 0 {
		return errors.New("This engine does not support resuming")
	}
	home, _ := os.UserHomeDir()
	if s.root != "" && s.root != home {
		return errors.New("Open sessions from another home directory on the computer")
	}
	if s.storePath != "" {
		if _, err := os.Stat(s.storePath); err != nil {
			return errors.New("Saved conversation is no longer available; refresh the index")
		}
	}
	if s.resumeDir == "" {
		return errors.New("Session has no working directory")
	}
	if fi, e := os.Stat(s.resumeDir); e != nil || !fi.IsDir() {
		return errors.New("Working directory is missing; recover it on the computer")
	}
	if _, e := exec.LookPath(s.resumeArgv[0]); e != nil {
		return errors.New("Install this engine on the computer to resume")
	}
	return nil
}
