package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Folders typed on the page: completion while one is typed, and the check every folder a change
// names goes through. Both stay inside the person's home folder: a path is cleaned and its links
// resolved before it is compared, so `..`, a link that points out of the home folder and a path
// spelled through one are refused; nothing outside it is listed or accepted.

// webFolderCap is how many completions one request lists.
const webFolderCap = 12

// webHomes is the home folder as written and with its links resolved.
func webHomes() (home, real string, err error) {
	home, err = os.UserHomeDir()
	if err == nil {
		real, err = filepath.EvalSymlinks(home)
	}
	if err != nil {
		return "", "", fmt.Errorf("the home folder cannot be read: %v", err)
	}
	return home, real, nil
}

func under(path, root string) bool { return strings.HasPrefix(path, root+string(filepath.Separator)) }

// webTyped is a typed folder as an absolute, cleaned path, or why it cannot be one.
func webTyped(input, home string) (string, error) {
	if len(input) > 1024 || strings.ContainsFunc(input, unicode.IsControl) {
		return "", fmt.Errorf("that is not a folder name")
	}
	p := strings.TrimSpace(input)
	switch {
	case p == "~" || p == "":
		p = home
	case strings.HasPrefix(p, "~/"):
		p = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		return "", fmt.Errorf("give the folder as ~/… or a full path")
	}
	return filepath.Clean(p), nil
}

// webFolder is a folder a change may name: one that exists, inside the home folder (not the home
// folder itself), as its resolved path.
func webFolder(input string) (string, error) {
	home, real, err := webHomes()
	if err != nil {
		return "", err
	}
	p, err := webTyped(input, home)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("%s is not a folder", tildeHome(p))
	}
	if !under(resolved, real) {
		return "", fmt.Errorf("%s is not inside your home folder: the page only adds folders inside it", tildeHome(p))
	}
	if webOwnState(resolved, real) {
		return "", fmt.Errorf("%s is Partyline's own state folder: it cannot be put in a boundary", tildeHome(p))
	}
	if st, err := os.Stat(resolved); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a folder", tildeHome(p))
	}
	return resolved, nil
}

// webFolderHit is one completion.
type webFolderHit struct {
	Path string `json:"path"` // as typed: ~/…/
}

// webProtected are the folders right under the home folder that macOS guards with its privacy
// prompts (and Partyline's own state). The watcher serves the page, so a listing that looked inside
// one would ask macOS on the watcher's behalf, or fail silently: they are left out of the home
// folder's listing, and listed into only when the person types a path inside one.
var webProtected = map[string]bool{"Desktop": true, "Documents": true, "Downloads": true, "Library": true, "Pictures": true,
	"Movies": true, "Music": true, "iCloud Drive": true, ".Trash": true, ".partyline": true}

// webCompleteFolders lists the folders that complete q, inside the home folder only: the entries
// of the one folder typed, read once (as the menu's completeFolder does). Nothing inside an entry
// is looked at, a link is not followed, and the guarded folders are left out of the home folder's
// listing (webProtected).
func webCompleteFolders(q string) ([]webFolderHit, error) {
	home, real, err := webHomes()
	if err != nil {
		return nil, err
	}
	// The folder is what is typed up to the last /, the prefix what follows it, taken as typed:
	// cleaning the whole path first would turn "~/." into the home folder's own name.
	typed, prefix := strings.TrimSpace(q), ""
	if i := strings.LastIndex(typed, "/"); i >= 0 && typed != "~" {
		typed, prefix = typed[:i+1], typed[i+1:]
	} else if typed != "~" && typed != "" {
		return nil, fmt.Errorf("give the folder as ~/… or a full path")
	}
	dir, err := webTyped(typed, home)
	if err != nil {
		return nil, err
	}
	if prefix == "." || prefix == ".." {
		prefix = "." // the folder's hidden entries; never its parent
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil || realDir != real && !under(realDir, real) || webOwnState(realDir, real) {
		return []webFolderHit{}, nil
	}
	entries, err := os.ReadDir(realDir)
	if err != nil {
		return []webFolderHit{}, nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		switch {
		case !e.IsDir(), !strings.HasPrefix(name, prefix), prefix == "" && strings.HasPrefix(name, "."):
		case realDir == real && webProtected[name]:
		default:
			names = append(names, name)
		}
	}
	sort.Strings(names)
	hits := []webFolderHit{}
	for _, name := range names[:min(len(names), webFolderCap)] {
		hits = append(hits, webFolderHit{Path: "~" + strings.TrimPrefix(filepath.Join(realDir, name), real) + "/"})
	}
	return hits, nil
}

// webOwnState: path is Partyline's own state folder (~/.partyline) or inside it.
func webOwnState(path, realHome string) bool {
	own := filepath.Join(realHome, ".partyline")
	return path == own || under(path, own)
}

// boundaryWebFolders answers ?q= with the folders that complete it.
func boundaryWebFolders(w http.ResponseWriter, r *http.Request) {
	hits, err := webCompleteFolders(r.URL.Query().Get("q"))
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{"folders": hits})
}

// webMCPOffer is a server a session in the folder would be given, and where it is defined.
type webMCPOffer struct {
	Name string `json:"name"`
	From string `json:"from"`
}

// boundaryWebMCP is the MCP servers claude, codex and opencode would give a session in a folder
// (?folder=, in the home folder) or in a boundary's first folder (?b=), as the menu's form offers
// them: names and where they are defined, nothing else. With neither, the home folder's.
func boundaryWebMCP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	acts := boundaryWebActs()
	dir := ""
	switch {
	case q.Get("folder") != "":
		d, err := webFolder(q.Get("folder"))
		if err != nil {
			bwRefuse(w, http.StatusBadRequest, err.Error())
			return
		}
		dir = d
	case q.Get("b") != "":
		g, err := bwGroup(acts, q.Get("b"))
		if err != nil {
			bwRefuse(w, http.StatusNotFound, err.Error())
			return
		}
		if len(g.Folders) > 0 {
			dir = g.Folders[0].Path
		}
	}
	offers := []webMCPOffer{}
	if acts.mcpOffers != nil {
		for _, o := range acts.mcpOffers(dir) {
			offers = append(offers, webMCPOffer{Name: o.name, From: o.from})
		}
	}
	bwJSON(w, http.StatusOK, map[string]any{"own": partylineMCP, "offers": offers})
}
