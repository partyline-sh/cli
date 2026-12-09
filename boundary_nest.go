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
