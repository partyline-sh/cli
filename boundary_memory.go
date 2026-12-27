package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Memory by hand and a data boundary. The hooks are off inside one (boundary_off.go). The
// commands a person or a session types are decided here:
//
//   - Memory kept in the repository itself (<repo>/memory) still works by hand inside a boundary:
//     the files stay in the repository, and nothing is committed or pushed for it.
//   - Memory kept anywhere else is off there. A repository bound to a shared project keeps its
//     facts in a clone outside the repository that partyline commits and pushes, and hands to
//     sessions in the project's other repositories: nothing is written to it, read from it or
//     synced through it for a folder in a boundary.
//   - A session outside a boundary is never handed a fact whose source is a boundary's repository.
//
// Where membership cannot be answered, each of them refuses.

const memoryOutsideFeature = "memory kept outside the repository"

// memorySideRepoOff is why the shared project memory is not used for work in dir, or nil.
func memorySideRepoOff(what, dir string) error {
	return boundaryOff(what, memoryOutsideFeature, dir)
}

// memoryStoreInBoundary is where `ptln memory` reads and writes for cwd when cwd is in a
// boundary: the repository's own memory folder, or a refusal. decided is false outside every
// boundary, where the usual rule applies.
func memoryStoreInBoundary(cwd string) (ws *projectWorkspace, decided bool, err error) {
	b, err := boundaryFor(cwd)
	if err != nil {
		return nil, true, fmt.Errorf("not using memory here: %v", err)
	}
	if b == nil {
		return nil, false, nil
	}
	root, isRepo := repoMemory(cwd)
	if !isRepo {
		return nil, true, fmt.Errorf("not using memory here: %s is in the boundary %s and is not a git repository, and inside a boundary only memory kept in the repository itself (<repo>/memory) is used. `ptln boundary check %s` shows the boundary", cwd, b.Path, cwd)
	}
	if !hasRepoMemory(root) && repoBoundToProject(root) {
		return nil, true, fmt.Errorf("not using this repository's shared project memory: %s is in the boundary %s, and %s is off inside a boundary. To keep memory in the repository itself, create %s. `ptln boundary check %s` shows the boundary",
			cwd, b.Path, memoryOutsideFeature, filepath.Join(root, "memory"), cwd)
	}
	return &projectWorkspace{Dir: root, Label: filepath.Base(root), repoLocal: true}, true, nil
}

// repoBoundToProject: the repository names a shared project in its .partyline.json.
func repoBoundToProject(root string) bool {
	var rb repoBind
	b, err := os.ReadFile(repoBindPath(root))
	return err == nil && json.Unmarshal(b, &rb) == nil && strings.TrimSpace(rb.Project) != ""
}

// factsForOutside is facts without those whose source is a repository in a boundary, for a
// session outside every boundary reading the shared memory of ws. A fact records its repository
// by the project's name for it; a boundary's repository is matched to that name by its remote.
// While the boundaries cannot be read, nothing from a shared memory is handed over.
func factsForOutside(ws *projectWorkspace, facts []fact) []fact {
	set := loadBoundaries()
	if set.broken != nil {
		return nil
	}
	if len(ws.File.Repos) == 0 { // a caller that knows only the label and the folder
		if full, err := loadProjectWorkspace(ws.Label); err == nil {
			ws = full
		}
	}
	withheld := map[string]bool{}
	for _, b := range set.list {
		if name := ws.repoNameFor(b.Path); name != "" {
			withheld[name] = true
		}
		withheld[filepath.Base(b.Path)] = true // a harvest names an unlisted repository by its folder
	}
	if len(withheld) == 0 {
		return facts
	}
	var out []fact
	for _, f := range facts {
		if !withheld[f.Repo] {
			out = append(out, f)
		}
	}
	return out
}
