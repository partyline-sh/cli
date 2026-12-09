package main

import "slices"

// Which open sessions a folder joining a boundary takes in, for the ctrl-\ menu's plan. It is
// membership itself (boundaryFor's match), asked of the boundaries as they will be once the
// folder has joined: so a scratch copy, a folder seen inside, a worktree elsewhere and a nested
// repository count as membership counts them, and a session in a folder of another boundary
// nested inside this one stays that boundary's (the nearest folder decides).

// boundaryJoinMember is the in of boundaryPlanFor for folder joining g (by g.key()), read from the
// boundaries file now. A session is in when, after the join, its folder's boundary is the folder.
func boundaryJoinMember(folder string, g boundaryGroup) func(dir string) (bool, error) {
	set := loadBoundaries()
	groups := slices.Clone(set.groups)
	for i := range groups {
		if groups[i].key() == g.key() {
			groups[i].Folders = append(slices.Clone(groups[i].Folders), boundaryFolder{Path: folder})
		}
	}
	after := set
	after.groups, after.list = groups, flattenGroups(groups)
	return func(dir string) (bool, error) {
		if dir == "" {
			return false, nil
		}
		b, _, err := after.match(dir)
		if err != nil {
			return false, err
		}
		return b != nil && b.Path == folder, nil
	}
}
