package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// A boundary as it is declared: a name and one set of rules (engines, models, default model)
// holding zero or more folders. Everything that decides membership and launches works on the
// folders one at a time, each carrying its boundary's rules (flattenGroups): a folder is what
// boundaryFor answers with, what the repository's marker names, and what the last-good list
// holds. A boundary with no folders yet covers nothing.
//
// Each folder's sessions are still kept from the files of the boundary's other folders (the read
// block is per folder, boundary_protect.go): one set of rules, not one shared workspace.

type boundaryFolder struct {
	ID   string `json:"id,omitempty"` // also in the repository's marker (boundary_repo.go)
	Path string `json:"path"`         // the repository (or plain directory), resolved
}

type boundaryGroup struct {
	EnginesMode  policyMode       `json:"engines_mode,omitempty"`
	ModelsMode   policyMode       `json:"models_mode,omitempty"`
	MCPMode      policyMode       `json:"mcp_mode,omitempty"`
	Name         string           `json:"name,omitempty"`
	Engines      []string         `json:"engines"`
	Models       []string         `json:"models"`
	DefaultModel string           `json:"default_model,omitempty"`
	MCP          []string         `json:"mcp,omitempty"`
	Folders      []boundaryFolder `json:"folders"`
}

// boundaryNameMax is the longest name, in characters.
const boundaryNameMax = 40

// rules is the boundary's rules on a folder at path.
func (g boundaryGroup) rules(f boundaryFolder) boundary {
	return boundary{ID: f.ID, Path: f.Path, Label: g.Name, Engines: g.Engines, Models: g.Models, DefaultModel: g.DefaultModel, MCP: g.MCP, EnginesMode: g.EnginesMode, ModelsMode: g.ModelsMode, MCPMode: g.MCPMode, Group: g.key()}
}

// key names the boundary within one reading of the file: its first folder, else its name.
func (g boundaryGroup) key() string {
	if len(g.Folders) > 0 {
		return g.Folders[0].Path
	}
	return "name:" + g.Name
}

// title is how the boundary is shown: its name, else its first folder's name.
func (g boundaryGroup) title() string {
	switch {
	case g.Name != "":
		return g.Name
	case len(g.Folders) > 0:
		return filepath.Base(g.Folders[0].Path)
	}
	return "(no name)"
}

// flattenGroups is every folder with its boundary's rules, in file order.
func flattenGroups(groups []boundaryGroup) []boundary {
	var list []boundary
	for _, g := range groups {
		for _, f := range g.Folders {
			list = append(list, g.rules(f))
		}
	}
	return list
}

// groupAt is the boundary and folder of the i-th entry of flattenGroups(groups).
func groupAt(groups []boundaryGroup, i int) (gi, fi int) {
	for gi = range groups {
		if i < len(groups[gi].Folders) {
			return gi, i
		}
		i -= len(groups[gi].Folders)
	}
	return -1, -1
}

// groupsOfFlat turns folders back into boundaries: folders read from one boundary (the same
// Group) go back into it, and a folder that names none is a boundary of its own.
func groupsOfFlat(list []boundary) []boundaryGroup {
	var groups []boundaryGroup
	at := map[string]int{}
	for _, b := range list {
		f := boundaryFolder{ID: b.ID, Path: b.Path}
		if i, ok := at[b.Group]; ok && b.Group != "" {
			groups[i].Folders = append(groups[i].Folders, f)
			continue
		}
		at[b.Group] = len(groups)
		groups = append(groups, boundaryGroup{Name: b.Label, Engines: b.Engines, Models: b.Models, DefaultModel: b.DefaultModel, MCP: b.MCP, EnginesMode: b.EnginesMode, ModelsMode: b.ModelsMode, MCPMode: b.MCPMode, Folders: []boundaryFolder{f}})
	}
	return groups
}

// tidy gives the lists their written form: [] rather than null.
func (g boundaryGroup) tidy() boundaryGroup {
	if g.EnginesMode == policyList {
		g.EnginesMode = ""
	}
	if g.ModelsMode == policyList {
		g.ModelsMode = ""
	}
	if g.MCPMode == policyList {
		g.MCPMode = ""
	}
	if g.Engines == nil {
		g.Engines = []string{}
	}
	if g.Models == nil {
		g.Models = []string{}
	}
	if g.Folders == nil {
		g.Folders = []boundaryFolder{}
	}
	return g
}

// validate refuses a boundary that cannot mean what it says, naming the value at fault. The form
// of a name is checked where a command sets one (checkGroupName): an older file's labels were
// never checked, and a file is not refused for one.
func (g boundaryGroup) validate() (value string, err error) {
	if len(g.Folders) == 0 {
		if g.Name == "" {
			return "", fmt.Errorf("a boundary with no folders needs a name")
		}
		return g.rules(boundaryFolder{Path: "/"}).validate()
	}
	for _, f := range g.Folders {
		if value, err := g.rules(f).validate(); err != nil {
			return value, err
		}
	}
	return "", nil
}

// checkGroupName refuses a name that is empty, malformed or used twice. The file may hold two
// boundaries of one name (an older file's labels); a command never makes a second.
func checkGroupName(groups []boundaryGroup, self int, name string) error {
	if name == "" {
		return fmt.Errorf("a boundary needs a name here (--name)")
	}
	if name != strings.TrimSpace(name) || strings.ContainsFunc(name, unicode.IsControl) || len([]rune(name)) > boundaryNameMax {
		return fmt.Errorf("%q is not a boundary name: at most %d characters, no control characters and no space at either end", name, boundaryNameMax)
	}
	for i, g := range groups {
		if i != self && strings.EqualFold(g.Name, name) {
			return fmt.Errorf("there is already a boundary named %q", g.Name)
		}
	}
	return nil
}

// findGroup is the boundary of that name, compared without case.
// An empty name finds nothing: a boundary with no name (an older file's) is named by its folder.
// Two boundaries of one name (an older file's labels, compared without case) are told apart by
// renaming one through a folder in it, which `edit <dir>` can do.
func findGroup(groups []boundaryGroup, name string) (int, error) {
	if strings.TrimSpace(name) == "" {
		return -1, fmt.Errorf("no boundary name was given. `ptln boundary ls` lists them")
	}
	at, n := -1, 0
	var ways []string
	for i, g := range groups {
		if strings.EqualFold(g.Name, name) {
			at, n = i, n+1
			if len(g.Folders) > 0 {
				ways = append(ways, "`ptln boundary edit "+quoteArg(g.Folders[0].Path)+" --name <another name>`")
			}
		}
	}
	switch {
	case n == 0:
		return -1, fmt.Errorf("no boundary is named %q. `ptln boundary ls` lists them", name)
	case n > 1 && len(ways) == 0:
		return -1, fmt.Errorf("%d boundaries are named %q and none has a folder to name it by; rename one in %s", n, name, boundariesPath())
	case n > 1:
		return -1, fmt.Errorf("%d boundaries are named %q. Give one another name first: %s", n, name, strings.Join(ways, " or "))
	}
	return at, nil
}

// describe is the boundary as `ptln boundary ls` prints it. One with exactly one folder prints
// as a boundary always has: its folder, its name beside it.
func (g boundaryGroup) describe() string {
	if len(g.Folders) == 1 {
		return g.rules(g.Folders[0]).describe()
	}
	b := g.rules(boundaryFolder{})
	rest := strings.SplitN(b.describe(), "\n", 2)[1]
	folders := "none yet: add one with `ptln boundary add <dir> --to " + quoteArg(g.Name) + "`"
	if len(g.Folders) > 0 {
		var paths []string
		for _, f := range g.Folders {
			paths = append(paths, f.Path)
		}
		folders = strings.Join(paths, ", ")
	}
	return g.title() + "\n  folders        " + folders + "\n" + rest
}

// quoteArg is a name as it would be typed into a shell.
func quoteArg(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// boundaryFolderName derives a valid, unique name without making a folder-only
// creation fail on a duplicate or long basename.
func boundaryFolderName(groups []boundaryGroup, folder string) string {
	base := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(filepath.Base(folder))))
	if len(base) == 0 {
		base = []rune("folder")
	}
	if len(base) > boundaryNameMax {
		base = base[:boundaryNameMax]
	}
	base = []rune(strings.TrimSpace(string(base)))
	if len(base) == 0 || checkGroupName(nil, -1, string(base)) != nil {
		base = []rune("folder")
	}
	name := string(base)
	for n := 2; checkGroupName(groups, -1, name) != nil; n++ {
		suffix := fmt.Sprintf("-%d", n)
		name = string(base[:min(len(base), boundaryNameMax-len(suffix))]) + suffix
	}
	return name
}
