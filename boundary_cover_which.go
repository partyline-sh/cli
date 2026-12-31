package main

// Which boundary a session that needs a restart needs it for. coverage (boundary_cover.go) says
// a running session is not kept from every boundary; this says which boundaries' paths it can
// still read, so a boundary's screen restarts only the sessions that can read that boundary.

// unblocked is every path s must be kept from and was not blocked from when it started: all of
// them when it was started with no read block. An error: what it must be kept from cannot be
// worked out, so which boundary it can read is unknown.
func (s runningSession) unblocked() ([]string, error) {
	ask := s.spec
	if ask.Dir == "" {
		ask.Dir = s.startDir
	}
	now, err := sessionProtectedPaths(ask)
	if err != nil {
		return nil, err
	}
	had, tagged := decodeCover(s.cover)
	if !tagged {
		return now, nil
	}
	var out []string
	for _, p := range now {
		if !withinAny(p, had) {
			out = append(out, p)
		}
	}
	return out, nil
}

// groupReach is every path g's files live at: each folder's copies (its worktrees, the git
// directory, partyline's copies), the folders seen inside it, and claude's transcripts of them.
// The same paths protectedPaths keeps from a session outside g.
func groupReach(g boundaryGroup) []string {
	var all []string
	for _, f := range g.Folders {
		b := g.rules(f)
		copies, err := boundaryCopies(f.Path)
		if err != nil {
			copies = []string{f.Path}
		}
		all = append(all, copies...)
		all = append(all, seenFolders(&b)...)
	}
	all = append(all, scratchCopiesOf(all)...)
	return append(all, claudeTranscriptFolders(all)...)
}

// reaches says whether one of paths is, holds or lies in one of reach.
func reaches(paths, reach []string) bool {
	for _, p := range paths {
		for _, r := range reach {
			if p == r || pathUnder(p, r) || pathUnder(r, p) {
				return true
			}
		}
	}
	return false
}
