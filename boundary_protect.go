package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	eng "partyline.sh/partyline/internal/engine"
)

// What a boundary keeps from sessions started outside it: the paths its files live at. This is
// the one list both engines' read blocks are built from (claude_readblock.go,
// codex_readblock.go). Membership itself is boundaryFor's; nothing here decides what is inside a boundary.

// boundaryCopies is every path the files of the boundary listed at root live at now: its
// path, the repository's main working tree and every linked worktree, the git common directory
// when it lies outside all of those (a separate git directory: its objects hold every committed
// file), and each temporary copy partyline made of it that still exists. All resolved.
func boundaryCopies(root string) ([]string, error) {
	at := resolveDir(root)
	paths := []string{at}
	if repoCommonDirFS(at) != "" {
		common, err := gitCommonDir(at)
		if err != nil {
			return nil, fmt.Errorf("git could not be asked about the boundary's repository %s (%v), so what must be kept from a session outside it is unknown. `ptln boundary check %s` asks again", root, err, root)
		}
		if filepath.Base(common) == ".git" {
			paths = append(paths, filepath.Dir(common))
		}
		for _, tree := range registeredWorktrees(common) {
			paths = append(paths, resolveDir(tree))
		}
		paths = append(paths, common) // dropped below when it lies in a working tree
	}
	return append(paths, scratchCopiesOf(paths)...), nil
}

// scratchCopiesOf is each temporary copy partyline made of a folder in trees that still exists,
// resolved.
func scratchCopiesOf(trees []string) []string {
	var out []string
	entries, _ := os.ReadDir(scratchRecords())
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(scratchRecords(), e.Name()))
		var rec scratchRecord
		if err != nil || json.Unmarshal(b, &rec) != nil || rec.Source == "" || !filepath.IsAbs(rec.Path) {
			continue
		}
		if _, err := os.Stat(rec.Path); err == nil && withinAny(resolveDir(rec.Source), trees) && !slices.Contains(out, resolveDir(rec.Path)) {
			out = append(out, resolveDir(rec.Path))
		}
	}
	return out
}

func withinAny(path string, parents []string) bool {
	for _, p := range parents {
		if path == p || pathUnder(path, p) {
			return true
		}
	}
	return false
}

// protectedPaths lists what a session must not read: the copies of EVERY boundary except the
// ones it is inside (inside names their paths). A path that lies in another listed path is left
// out. While the boundaries file cannot be read the last good list of paths stands in for it;
// with no such list either, the answer is unknown and the error says how to fix the file.
func protectedPaths(inside ...string) ([]string, error) {
	set := loadBoundaries()
	roots := boundaryPaths(set.list)
	switch {
	case set.unknown:
		return nil, fmt.Errorf("%w, and no list of the boundaries it declared survives, so what must be kept from a session is unknown. %s", set.broken, boundaryFixFile)
	case set.broken != nil:
		roots = set.paths
	}
	var all []string
	within := func(root string) bool {
		return slices.ContainsFunc(inside, func(in string) bool { return in == root || sameOnDisk(in, root) })
	}
	for _, root := range roots {
		if within(root) {
			continue
		}
		copies, err := boundaryCopies(root)
		if err != nil {
			return nil, err
		}
		all = append(all, copies...)
	}
	// And every folder seen inside one that still exists (boundary_seen.go): a working tree git
	// cannot name from the repository, a worktree whose registration was pruned. With the file
	// unreadable the record cannot be tied to a boundary, so all of it is kept from the session.
	for i := range set.list {
		if !within(set.list[i].Path) {
			all = append(all, seenFolders(&set.list[i])...)
		}
	}
	if set.broken != nil {
		for _, folders := range readBoundariesSeen() {
			for _, f := range folders {
				if _, err := os.Stat(f); err == nil {
					all = append(all, f)
				}
			}
		}
	}
	// And partyline's copies of the folders on the record, and claude's own transcripts of the
	// sessions that worked in any of them (claude_settings_warn.go).
	all = append(all, scratchCopiesOf(all)...)
	all = append(all, claudeTranscriptFolders(all)...)
	var out []string
	for i, p := range all {
		if !slices.Contains(all[:i], p) && !slices.ContainsFunc(all, func(q string) bool { return pathUnder(p, q) }) {
			out = append(out, p)
		}
	}
	// And the session search index (search_member.go). It never holds a boundary's
	// conversations once a run has seen the boundary, but a session that worked in a folder
	// before the folder joined one has rows there until that run, so a session that is kept
	// from any boundary is kept from the index too.
	// And the files that hold restricted claude sessions' MCP servers (boundary_mcp_files.go): one
	// for a session inside a boundary holds servers that boundary claims.
	if len(out) > 0 {
		out = append(out, resolveDir(searchDir()), resolveDir(mcpConfigDir()))
	}
	return out, nil
}

// launchDirs is where sp works: the folder it starts in, its copy's source repository, and the
// directories its own flags name. The same directories boundaryAllowsLaunch asks about
// (boundary_launch.go), which keeps its own copy of this: there the order decides which folder a
// refusal names, and a folder that cannot be found is refused only while a boundary is declared.
// A change to which directories a launch works in is made in both.
func launchDirs(sp Spec) ([]string, error) {
	dir := sp.Dir
	if dir == "" {
		cwd, err := launchCwd()
		if err != nil {
			return nil, fmt.Errorf("the folder it would start in cannot be found (%v)", err)
		}
		dir = cwd
	}
	dirs := []string{dir}
	if sp.Source != "" {
		dirs = append(dirs, sp.Source)
	}
	if len(sp.Argv) > 0 {
		dirs = append(dirs, eng.SessionDirs(filepath.Base(sp.Argv[0]), sp.Argv, dir)...)
	}
	return dirs, nil
}

// sessionProtectedPaths is protectedPaths for the session sp: every boundary it does not work
// in. nil with no error means there is nothing to keep from it (no boundary is declared, or it
// is inside the only one). A session whose own folder lies in a path it must not read cannot be
// started: the block would close its own files to it.
func sessionProtectedPaths(sp Spec) ([]string, error) {
	if !boundariesDeclared() {
		return nil, nil
	}
	dirs, err := launchDirs(sp)
	if err != nil {
		return nil, err
	}
	var inside []string
	for _, d := range dirs {
		b, err := boundaryFor(d)
		if err != nil {
			return nil, err
		}
		if b != nil {
			inside = append(inside, b.Path)
		}
	}
	paths, err := protectedPaths(inside...)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		for _, p := range paths {
			if at := resolveDir(d); at == p || pathUnder(at, p) {
				return nil, fmt.Errorf("it works in %s, which lies in %s, and that is kept from every session outside its boundary", d, p)
			}
		}
	}
	// codex reads an image it is told to attach itself, not through a sandboxed tool, and sends it
	// to the model: one inside a boundary it is kept from is a path it would read.
	if len(sp.Argv) > 0 && filepath.Base(sp.Argv[0]) == "codex" {
		for _, image := range eng.CodexImages(sp.Argv, dirs[0]) {
			for _, p := range paths {
				if at := resolveDir(image); at == p || pathUnder(at, p) {
					return nil, fmt.Errorf("its command attaches %s, which lies in %s, and that is kept from every session outside its boundary", image, p)
				}
			}
		}
	}
	return paths, nil
}
