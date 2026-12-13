package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Taking a folder out of a boundary, and removing a boundary, from the page: `ptln boundary rm
// <dir>` and `rm --boundary <name>` through their own functions. Neither has a plan of the
// restarting kind, so the page is shown what the menu says before it (which sessions nothing
// restricts any more) with an id of exactly that, and the removal is done only while it still
// holds: a session that joined or left since gets the new text instead.

// bwRemoval is what a removal will do, said, with its id.
type bwRemoval struct {
	ID   string `json:"id"`
	Head string `json:"head"`
	Text string `json:"text"`
}

func bwRemovalID(parts ...any) string {
	raw, _ := json.Marshal(parts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:5])
}

// bwTabs is the sessions named as the menu names them: tab and title.
func bwTabs(rows []tmuxMenuItem, keep func(tmuxMenuItem) bool) (names []string, panes []string) {
	for _, it := range sessionsWithRefs(rows) {
		if keep(it) {
			names = append(names, "tab "+rowRef(it)+" ("+sessionOf(it, nil).Title+")")
			panes = append(panes, it.paneID+"\t"+it.sessKey+"\t"+it.nativeID)
		}
	}
	return names, panes
}

// bwFolderOutPlan is taking folder out of g, as the menu's f says it.
func bwFolderOutPlan(acts *boundaryActs, g boundaryGroup, folder string) (bwRemoval, error) {
	if !slices.ContainsFunc(g.Folders, func(f boundaryFolder) bool { return f.Path == folder }) {
		return bwRemoval{}, fmt.Errorf("%s is not one of %s's folders", folder, g.title())
	}
	names, panes := bwTabs(acts.fresh(), func(it tmuxMenuItem) bool { return it.bound.in && it.bound.path == folder })
	text := tildeHome(folder) + " leaves " + g.title() + ": its marker goes, and nothing restricts the sessions in it any more"
	if len(names) > 0 {
		text += " (" + strings.Join(names, ", ") + ")"
	}
	text += "."
	if len(g.Folders) == 1 {
		text += " It is the last folder, so the boundary goes with it."
	}
	return bwRemoval{ID: bwRemovalID("folder", g.key(), folder, len(g.Folders), panes), Head: "Take " + tildeHome(folder) + " out of " + g.title() + "?", Text: text}, nil
}

// bwRemovePlan is removing g, as the menu's d says it.
func bwRemovePlan(acts *boundaryActs, g boundaryGroup) bwRemoval {
	names, panes := bwTabs(acts.fresh(), func(it tmuxMenuItem) bool { return it.bound.in && it.bound.group == g.key() })
	var folders []string
	for _, f := range g.Folders {
		folders = append(folders, f.Path)
	}
	text := fmt.Sprintf("Removes %s and its %d %s: nothing in them is restricted or kept from other sessions any more.", g.title(), len(g.Folders), plural(len(g.Folders), "folder", "folders"))
	if len(names) > 0 {
		text += " Still running in it, with nothing restricting them: " + strings.Join(names, ", ") + "."
	}
	return bwRemoval{ID: bwRemovalID("boundary", g.key(), g.Name, folders, panes), Head: "Remove " + g.title() + "?", Text: text}
}

// bwRemoved answers with what a removal printed, as the menu's boundChange says it.
func bwRemoved(w http.ResponseWriter, out string, err error) {
	if err != nil && out == "" {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	note := firstLineOf(out) // removed from the file; err, if any, is what was left after it
	if err != nil {
		note += ". " + err.Error()
	}
	bwJSON(w, http.StatusOK, map[string]any{"done": err == nil, "note": note})
}

// bwRemoval reads a removal request and the boundary it names.
func bwRemovalAsk(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (*boundaryActs, boundaryGroup, bool) {
	if !bwRead(w, r, ask) {
		return nil, boundaryGroup{}, false
	}
	acts := boundaryWebActs()
	g, err := bwGroup(acts, ask.B)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return nil, g, false
	}
	return acts, g, true
}

// bwStale answers a removal whose text changed since it was shown.
func bwStale(w http.ResponseWriter, ask bwPlanAsk, now bwRemoval) bool {
	switch {
	case ask.Plan == "":
		bwRefuse(w, http.StatusBadRequest, "nothing was done: send the id of what was shown")
	case ask.Plan != now.ID:
		bwJSON(w, http.StatusConflict, map[string]any{"changed": true, "error": planChangedNote, "removal": now})
	default:
		return false
	}
	return true
}

func boundaryWebFolderOutPlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, g, ok := bwRemovalAsk(w, r, &ask)
	if !ok {
		return
	}
	now, err := bwFolderOutPlan(acts, g, ask.Folder)
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{"removal": now})
}

func boundaryWebFolderOut(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, g, ok := bwRemovalAsk(w, r, &ask)
	if !ok {
		return
	}
	now, err := bwFolderOutPlan(acts, g, ask.Folder)
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	if !bwStale(w, ask, now) {
		out, err := acts.rmFolder(ask.Folder)
		bwRemoved(w, out, err)
	}
}

func boundaryWebRemovePlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	if acts, g, ok := bwRemovalAsk(w, r, &ask); ok {
		bwJSON(w, http.StatusOK, map[string]any{"removal": bwRemovePlan(acts, g)})
	}
}

func boundaryWebRemove(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, g, ok := bwRemovalAsk(w, r, &ask)
	if !ok {
		return
	}
	if !bwStale(w, ask, bwRemovePlan(acts, g)) {
		out, err := acts.rmGroup(g)
		bwRemoved(w, out, err)
	}
}
