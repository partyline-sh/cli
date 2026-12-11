package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
)

// `ptln loop backlog ls` and `auto`: what waits, and which repositories start their next item by
// themselves.

func backlogList(f backlogFlags, out io.Writer) error {
	if len(f.rest) > 0 {
		return fmt.Errorf("usage: ptln loop backlog ls [--repo <dir>] [--json]")
	}
	repo := ""
	if f.repo != "" {
		var err error
		if repo, err = backlogRepo(f.repo); err != nil {
			return err
		}
	}
	b, err := loadBacklog()
	if err != nil {
		return err
	}
	items := b.sorted(repo)
	if f.json {
		// Each item as stored, and whether its repository starts the next one by itself.
		type listed struct {
			backlogItemFields
			Auto bool `json:"auto_start,omitempty"`
			// Own: its repository opens a session for an item whose own session is gone.
			Own bool `json:"own_session,omitempty"`
		}
		list := []listed{}
		for _, it := range items {
			_, own := b.ownEngine(it.Repo)
			list = append(list, listed{backlogItemFields(it), b.Auto[it.Repo], own})
		}
		data, _ := json.MarshalIndent(list, "", "  ")
		fmt.Fprintln(out, string(data))
		return nil
	}
	if len(items) == 0 {
		fmt.Fprintln(out, "nothing in the backlog")
	}
	for _, it := range items {
		fmt.Fprintf(out, "%s  %-12s %-20s %s  (%s)\n", termSafe(it.ID), it.label(), termSafe(commonDirName(it.Repo)), termSafe(it.Title), termSafe(it.where()))
		if it.Checkout != "" {
			fmt.Fprintf(out, "        builds in %s on %s\n", termSafe(it.Checkout), termSafe(orNone(it.Branch)))
		}
	}
	project := ""
	if repo != "" {
		project = commonDirName(repo)
	}
	if on := b.autoRepos(project); len(on) > 0 {
		fmt.Fprintf(out, "starts the next item by itself when a loop finishes: %s\n", termSafe(strings.Join(on, ", ")))
	}
	var own []string
	for repo, engine := range b.Own {
		if name := commonDirName(repo); b.Auto[repo] && (project == "" || name == project) {
			own = append(own, strings.TrimSpace(name+" "+engine))
		}
	}
	if sort.Strings(own); len(own) > 0 {
		fmt.Fprintf(out, "opens a session of its own for an item whose session is gone: %s\n", termSafe(strings.Join(own, ", ")))
	}
	return nil
}

// backlogAutoCmd is `ptln loop backlog auto (on|off)`: the per-repository switch, off by default.
func backlogAutoCmd(f backlogFlags, out io.Writer) error {
	if len(f.rest) != 1 || f.rest[0] != "on" && f.rest[0] != "off" || f.own && f.rest[0] == "off" {
		return fmt.Errorf("usage: ptln loop backlog auto (on|off) [--own-session [claude|codex]] [--repo <dir>]")
	}
	if f.own && f.ownEngine != "" && !slices.Contains(backlogOwnEngines, f.ownEngine) {
		return fmt.Errorf("--own-session cannot open a session on %q: only claude and codex work, because the item is handed over by typing one line into an idle, empty prompt, and those are the two prompts partyline recognises", f.ownEngine)
	}
	dir := f.repo
	if dir == "" {
		dir, _ = os.Getwd()
	}
	repo, err := backlogRepo(dir)
	if err != nil {
		return err
	}
	if err := backlogAutoSet(repo, f.rest[0] == "on", f.own, f.ownEngine); err != nil {
		return err
	}
	if f.rest[0] == "off" {
		fmt.Fprintf(out, "%s: backlog items start only when you start them\n", commonDirName(repo))
		return nil
	}
	fmt.Fprintf(out, "%s: the next brief or batch in its backlog starts by itself when the loop before it is finished. It does not when that loop failed or was stopped, its checkout cannot be built in (gone, on another branch, on the default branch, or with uncommitted changes), or an account is low on its allowance; the top card says why.\n", commonDirName(repo))
	if f.own {
		engine := "the engine of the session that added it"
		if f.ownEngine != "" {
			engine = f.ownEngine
		}
		fmt.Fprintf(out, "When the session that added an item is gone, partyline opens a session for it (%s) as a new tab in its checkout, without switching to it, and types one line there once its prompt is idle and empty: the instruction to run `ptln loop backlog start <id>`. An idea never gets a session.\n", engine)
	}
	return nil
}
