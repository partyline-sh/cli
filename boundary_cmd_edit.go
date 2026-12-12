package main

import (
	"fmt"
	"io"
)

// Changing a boundary's rules or name: by a folder in it, or by its name. The change applies to
// every folder in it.

func boundaryEdit(dir string, flags map[string]string, out io.Writer) error {
	return boundaryEditWith(func(groups []boundaryGroup) (int, error) {
		list := flattenGroups(groups)
		i, err := boundaryIndex(list, dir)
		if err != nil {
			return -1, err
		}
		gi, fi := groupAt(groups, i)
		groups[gi].Folders[fi].Path = list[i].Path // where its repository is now, if it was moved
		return gi, nil
	}, flags, out)
}

// boundaryEditNamed is `edit --boundary <name>`: the boundary by its name, folders or none.
func boundaryEditNamed(name string, flags map[string]string, out io.Writer) error {
	return boundaryEditWith(func(groups []boundaryGroup) (int, error) { return findGroup(groups, name) }, flags, out)
}

func boundaryEditWith(find func([]boundaryGroup) (int, error), flags map[string]string, out io.Writer) error {
	if len(flags) == 0 {
		return fmt.Errorf("ptln boundary edit: nothing to change\n%s", boundaryUsage)
	}
	var edited boundaryGroup
	err := changeBoundaries(func(groups []boundaryGroup) ([]boundaryGroup, error) {
		gi, err := find(groups)
		if err != nil {
			return nil, err
		}
		g := groups[gi]
		b, err := g.rules(boundaryFolder{Path: "/"}).applyMCP(flags)
		if err != nil {
			return nil, fmt.Errorf("boundary not changed: %w", err)
		}
		b = b.apply(flags)
		g.Name, g.Engines, g.Models, g.DefaultModel, g.MCP = b.Label, b.Engines, b.Models, b.DefaultModel, b.MCP
		if _, renamed := flags["--name"]; renamed && (g.Name != "" || len(g.Folders) != 1) {
			if err := checkGroupName(groups, gi, g.Name); err != nil {
				return nil, fmt.Errorf("boundary not changed: %w", err)
			}
		}
		if _, err := g.validate(); err != nil {
			return nil, fmt.Errorf("boundary not changed: %w", err)
		}
		groups[gi], edited = g, g
		return groups, nil
	})
	if err == nil {
		fmt.Fprintf(out, "boundary changed:\n%s", edited.describe())
		if _, set := flags["--mcp"]; set || flags["--mcp-add"] != "" {
			fmt.Fprint(out, mcpCredentialNote)
		}
		uncoveredSessions(out)
	}
	return err
}
