package main

import "fmt"

// A folder never holds another boundary's folder. Membership takes the nearest listed folder
// (boundary_member_listed.go), so an outer folder's rules would not reach the inner one; but a
// pair like that makes it easy to believe the outer rules hold everywhere under the outer
// folder, and add is where it would be made. Folders of the boundary being joined may lie inside
// (the same rules either way).

// nestedFolderError refuses adding path to the boundary at index into (-1 for a new boundary)
// when path holds a folder of a different boundary, naming it.
func nestedFolderError(groups []boundaryGroup, path string, into int) error {
	for gi, g := range groups {
		if gi == into {
			continue
		}
		for _, f := range g.Folders {
			if pathUnder(f.Path, path) {
				return fmt.Errorf("%s holds %s, a folder of the boundary %s, and a folder cannot hold another boundary's folder. Take that folder out first (`ptln boundary rm %s`), or add a folder that does not hold it", path, f.Path, g.title(), quoteArg(f.Path))
			}
		}
	}
	return nil
}

// alreadyInError is how `boundary add` refuses a folder that is already in a boundary.
func alreadyInError(path, in string) error {
	return fmt.Errorf("%s is already in the boundary %s. Change it with `ptln boundary edit %s`", path, in, in)
}

// joinedFolderError refuses path when it is, or is inside, a folder the boundaries list (the
// nearest one is named), as `boundary add` does once membership answers. A plan asks it so it
// never shows steps the add would then refuse.
func joinedFolderError(groups []boundaryGroup, path string) error {
	near := ""
	for _, g := range groups {
		for _, f := range g.Folders {
			if (f.Path == path || pathUnder(path, f.Path)) && len(f.Path) > len(near) {
				near = f.Path
			}
		}
	}
	if near == "" {
		return nil
	}
	return alreadyInError(path, near)
}
