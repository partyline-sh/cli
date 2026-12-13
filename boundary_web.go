package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The Boundaries page of the local web page: every boundary with its status, one boundary's
// sessions, and the changes the ctrl-\ menu's Boundaries screens and `ptln boundary` make, done
// through the same functions (boundaryActs, boundary_manage*.go), so a rule is never worked out a
// second time here. Reading needs the page's cookie; every plan and every change also needs its
// token in a header (localpage.go). A refusal comes back in the shared function's own words, as
// {"error": text}. Nothing here shows more of a session than `ptln boundary show --json` does.

// boundaryWebActs is the actions the page uses; a test stands in.
var boundaryWebActs = boundaryActions

// webBoundary is a boundary as the page reads it: the summary's entry and its MCP list.
type webBoundary struct {
	boundaryInfo
	MCP []string `json:"mcp"`
}

// webOff is one thing Partyline turns off inside a boundary, from boundaryOffList.
type webOff struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// boundaryRoutes adds the page and its API.
func boundaryRoutes(page *localPage) {
	page.read("/boundaries", func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.URL.Path = "/boundaries.html"
		page.static.ServeHTTP(w, r)
	})
	page.read("/api/boundaries", boundaryWebList)
	page.read("/api/boundaries/one", boundaryWebOne)
	page.read("/api/boundaries/models", boundaryWebModels)
	page.read("/api/boundaries/folders", boundaryWebFolders)
	page.read("/api/boundaries/mcp", boundaryWebMCP)
	for path, h := range map[string]http.HandlerFunc{
		"/api/boundaries/create/plan":        boundaryWebCreatePlan,
		"/api/boundaries/create":             boundaryWebCreate,
		"/api/boundaries/picker":             boundaryWebPicker,
		"/api/boundaries/repair":             boundaryWebRepair,
		"/api/boundaries/edit":               boundaryWebEdit,
		"/api/boundaries/remove/plan":        boundaryWebRemovePlan,
		"/api/boundaries/remove":             boundaryWebRemove,
		"/api/boundaries/folder/plan":        boundaryWebFolderPlan,
		"/api/boundaries/folder/add":         boundaryWebFolderAdd,
		"/api/boundaries/folder/remove/plan": boundaryWebFolderOutPlan,
		"/api/boundaries/folder/remove":      boundaryWebFolderOut,
		"/api/boundaries/move/plan":          boundaryWebMovePlan,
		"/api/boundaries/move":               boundaryWebMove,
		"/api/boundaries/restart/plan":       boundaryWebRestartPlan,
		"/api/boundaries/restart":            boundaryWebRestart,
		"/api/boundaries/restart-one/plan":   boundaryWebRestartOnePlan,
		"/api/boundaries/restart-one":        boundaryWebRestartOne,
		"/api/boundaries/close/plan":         boundaryWebClosePlan,
		"/api/boundaries/close":              boundaryWebClose,
		"/api/boundaries/start":              boundaryWebStart,
	} {
		page.change(path, h)
	}
}

func bwJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// bwRefuse answers with text as the page shows it.
func bwRefuse(w http.ResponseWriter, status int, text string) {
	bwJSON(w, status, map[string]string{"error": text})
}

// bwRead reads a change's JSON body into v: one object, small, with no field v does not have.
func bwRead(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		bwRefuse(w, http.StatusBadRequest, "the request could not be read: "+err.Error())
		return false
	}
	return true
}

func bwHome() string {
	home, _ := os.UserHomeDir()
	return home
}

// bwGroup is the boundary b names: its key as the summary gives it, else its name.
func bwGroup(acts *boundaryActs, b string) (boundaryGroup, error) {
	if acts.problem != nil {
		if err := acts.problem(); err != nil {
			return boundaryGroup{}, err
		}
	}
	groups := acts.groups()
	if i := slices.IndexFunc(groups, func(g boundaryGroup) bool { return g.key() == b }); i >= 0 && b != "" {
		return groups[i], nil
	}
	i, err := findGroup(groups, b)
	if err != nil {
		return boundaryGroup{}, err
	}
	return groups[i], nil
}

// bwPaneID is how the page names a session: its tmux pane id, which stays with it.
var bwPaneID = regexp.MustCompile(`^%[0-9]{1,9}$`)

func bwPane(w http.ResponseWriter, ref string) bool {
	if !bwPaneID.MatchString(ref) {
		bwRefuse(w, http.StatusBadRequest, fmt.Sprintf("%q is not a session's pane id (%%12)", ref))
		return false
	}
	return true
}

// bwEngine refuses an engine Partyline does not know.
func bwEngine(name string) error {
	if !slices.Contains(eng.Names(), name) {
		return fmt.Errorf("%q is not an engine Partyline starts (%s)", name, strings.Join(eng.Names(), ", "))
	}
	return nil
}

// boundaryWebModels is what an engine lists on this machine (?engine=); with ?b=, the models that
// boundary offers a new session on it, as the menu's new-session screen offers them (startModels).
func boundaryWebModels(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	engine := q.Get("engine")
	if err := bwEngine(engine); err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts := boundaryWebActs()
	if q.Get("b") == "" {
		bwJSON(w, http.StatusOK, map[string]any{"listed": orEmpty(bwReadModels(acts, engine, q.Get("retry") == "1"))})
		return
	}
	g, err := bwGroup(acts, q.Get("b"))
	if err != nil {
		bwRefuse(w, http.StatusNotFound, err.Error())
		return
	}
	if !g.rules(boundaryFolder{}).allowsEngine(engine) {
		bwRefuse(w, http.StatusConflict, engine+" is not allowed in "+g.title())
		return
	}
	var listed []string
	if engine != "opencode" {
		listed = bwListModels(acts, engine)
	}
	bwJSON(w, http.StatusOK, map[string]any{"offers": orEmpty(startModels(g, engine, listed)), "opencode_own": startOpencodeModel, "own_default": "", "default_model": g.DefaultModel, "labels": startModelLabels(g, engine, listed)})
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
