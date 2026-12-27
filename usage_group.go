package main

import (
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// How report rows are named and ordered.

// usageKindName is how a kind is shown: a row with none is a person working in a session.
func usageKindName(kind string) string {
	if kind == "" {
		return "interactive"
	}
	return kind
}

func usageModelName(model string) string {
	if model == "" {
		return "unknown"
	}
	return model
}

// usageSorted orders rows: days newest first, anything else by what was paid at the full rate.
func usageSorted(m map[string]*usageLine, byDay bool) []usageLine {
	out := make([]usageLine, 0, len(m))
	for _, l := range m {
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if byDay {
			return a.Key > b.Key
		}
		if a.Tokens.fresh() != b.Tokens.fresh() {
			return a.Tokens.fresh() > b.Tokens.fresh()
		}
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.Engine < b.Engine
	})
	return out
}

// usageAccountName is how an account home is shown. Loop and job records do not say which account
// their engine ran under.
func usageAccountName(home string) string {
	if home == "" {
		return "not recorded"
	}
	return home
}

// matches reports whether a row passes the query's filters.
func (q usageQuery) matches(r usageRow) bool {
	return (q.Account == "" || q.Account == usageAccountName(r.Home)) &&
		(q.Engine == "" || q.Engine == r.Engine) &&
		(q.Model == "" || q.Model == usageModelName(r.Model)) &&
		(q.Kind == "" || q.Kind == usageKindName(r.Kind)) &&
		(q.Project == "" || q.Project == usageProjectOf(r.Folder))
}

// usageProjectOf names the project of a folder: its repository, found by git common directory so a
// worktree counts with its repository, when the folder still exists; else the folder itself. The
// answer is kept for the life of the process: the page asks for it on every refresh.
func usageProjectOf(folder string) string {
	if folder == "" {
		return "unknown"
	}
	usageProjects.Lock()
	defer usageProjects.Unlock()
	if name, ok := usageProjects.name[folder]; ok {
		return name
	}
	name := folder
	if info, err := os.Stat(folder); err == nil && info.IsDir() {
		if common := repoCommonDir(folder); filepath.Base(common) == ".git" {
			name = filepath.Dir(common)
		} else {
			name = common
		}
	}
	usageProjects.name[folder] = name
	return name
}

var usageProjects = struct {
	sync.Mutex
	name map[string]string
}{name: map[string]string{}}
