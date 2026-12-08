package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// The Backlog column of the Loops board: what waits to be started, in the order it will run. The
// board shows that order and never changes it: there is no key that moves a card.

// tabWithBacklog adds the backlog's cards to the board's rows, in their column's place. With no
// backlog file it returns rows as they came.
func tabWithBacklog(rows []tabRow) []tabRow {
	b, err := loadBacklog()
	if err != nil {
		// Said in the column: an empty one would read as nothing waiting.
		rows = append(rows, tabRow{Section: tabBacklog, Title: "The backlog cannot be read", Detail: "backlog.json", Where: "unreadable", Why: err.Error()})
	} else if len(b.Items) == 0 {
		return rows
	} else {
		for _, it := range b.sorted("") {
			name := commonDirName(it.Repo)
			rows = append(rows, tabRow{Section: tabBacklog, Backlog: it.ID, Repo: name, Project: name, Title: it.Title, Detail: it.label(), Where: it.state(), Why: it.why(), Note: it.note()})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Section < rows[j].Section })
	return rows
}

// tabBacklogActions is what the Backlog column's keys do to the stored backlog.
type tabBacklogActions struct {
	// add files a new idea under the repository dir is in, or with no dir the one the board's
	// filter names; place says whether that filter names exactly one repository, and checks a dir.
	add    func(project, dir, title, idea string) error
	place  func(project, dir string) error
	get    func(id string) (backlogItem, error)
	edit   func(id, title, idea string) error // the idea's text applies to an idea only
	remove func(id string) error
	start  func(id string) (string, error) // what happened, for the key line
	auto   func(project string) []string   // the repositories that start their next item by themselves
	page   func() error                    // opens the local page on the board, where the order is set
}

func tabBacklogStore() *tabBacklogActions {
	return &tabBacklogActions{
		place: func(project, dir string) error {
			_, _, _, err := backlogPlaceForBoard(project, dir)
			return err
		},
		add: func(project, dir, title, idea string) error {
			repo, checkout, branch, err := backlogPlaceForBoard(project, dir)
			if err != nil {
				return err
			}
			_, err = backlogAdd(backlogItem{Repo: repo, Checkout: checkout, Branch: branch, Title: title, Kind: backlogIdea, Idea: idea, AddedBy: "person"})
			return err
		},
		get: func(id string) (backlogItem, error) {
			b, err := loadBacklog()
			if err != nil {
				return backlogItem{}, err
			}
			if it := b.find(id); it != nil {
				return *it, nil
			}
			return backlogItem{}, fmt.Errorf("no backlog item %q", id)
		},
		edit: func(id, title, idea string) error {
			return backlogEdit(id, func(it *backlogItem) error {
				it.Title = title
				if it.Kind == backlogIdea {
					it.Idea = idea
				}
				return nil
			})
		},
		remove: backlogRemove,
		page:   boardPageOpen,
		auto: func(project string) []string {
			b, err := loadBacklog()
			if err != nil {
				return nil
			}
			return b.autoRepos(project)
		},
		start: func(id string) (string, error) {
			_, said, err := backlogStart(id, nil, "")
			return said, err
		},
	}
}

// backlogPlaceForBoard is where n adds to: the repository dir is in, with its checkout, or with no
// dir the one repository the board's filter names. The filter is a folder name, and two
// repositories can share one: the name is resolved to git common directories, and only a single
// match is taken. With no filter, or none or several matches, it is an error: n asks for the
// repository rather than guessing. A repository found by name has no checkout to record; an idea
// gets one when its brief is attached.
func backlogPlaceForBoard(project, dir string) (repo, checkout, branch string, err error) {
	if dir != "" {
		return backlogPlace(expandHome(strings.TrimSpace(dir)))
	}
	var found []string
	note := func(common string) {
		if common != "" && commonDirName(common) == project && !slices.Contains(found, common) {
			found = append(found, common)
		}
	}
	if b, err := loadBacklog(); err == nil {
		for _, it := range b.Items {
			note(it.Repo)
		}
	}
	for _, r := range loopRuns() {
		note(runCommonDir(r))
	}
	if project == "" || len(found) != 1 {
		return "", "", "", fmt.Errorf("which repository? %d are called %q", len(found), project)
	}
	return found[0], "", "", nil
}

// backlogDetailText is what ⏎ opens on a backlog card: the item's own text.
func backlogDetailText(id string) string {
	b, err := loadBacklog()
	if err != nil {
		return err.Error()
	}
	it := b.find(id)
	if it == nil {
		return "This item is no longer in the backlog."
	}
	var s strings.Builder
	fmt.Fprintf(&s, "%s · %s · backlog item %s\nadded by a %s, %s\n%s\n", it.label(), termSafe(commonDirName(it.Repo)), termSafe(it.ID), termSafe(it.AddedBy), it.Added.Local().Format("2006-01-02 15:04"), termSafe(it.where()))
	if it.Checkout != "" {
		fmt.Fprintf(&s, "builds in %s on %s\n", termSafe(it.Checkout), termSafe(orNone(it.Branch)))
	}
	if it.Kind == backlogIdea {
		if strings.TrimSpace(it.Idea) == "" {
			return s.String() + "\nNo text yet: e adds it."
		}
		return s.String() + "\n" + termSafeLines(it.Idea)
	}
	for _, c := range it.Checks {
		fmt.Fprintf(&s, "  $ %s\n", termSafe(c))
	}
	for i, brief := range it.Briefs {
		if it.Kind == backlogBatch {
			fmt.Fprintf(&s, "\nStep %d of %d\n", i+1, len(it.Briefs))
		}
		s.WriteString("\n" + termSafeLines(brief) + "\n")
	}
	return s.String()
}
