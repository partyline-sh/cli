package surfacescan

import (
	"os"
	"regexp"
	"sort"
	"strings"
)

// Environment variables are the self-host configuration surface. They are also the one facet with
// no single declaration anywhere — they are read at call sites all over the Go tree, which
// is why the required set for `deploy/stack/env.example` originally had to be reconstructed by
// hand from source. Extracting them is what lets `.env.example` and `ptln server doctor` be
// generated instead of remembered (Epic H).

// Only Go call sites are read: this is the CLI's environment. The website reads its own variables
// in its own repository, and scanning it here made docs/reference/environment.md differ depending
// on whether web/ happened to be checked out next to the CLI.
var goEnvRe = regexp.MustCompile(`os\.Getenv\(\s*"([A-Z][A-Z0-9_]*)"\s*\)`)

func scanEnv(root string) []Item {
	readers := map[string][]string{} // VAR -> files that read it

	walk(root, func(name string) bool {
		return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
	}, func(path string) {
		collect(root, path, goEnvRe, readers)
	})

	var out []Item
	for name, files := range readers {
		sort.Strings(files)
		// Cap the cited readers: a variable read in thirty places makes an unreadable entry, and
		// the useful signal is "who reads this at all", not an exhaustive index.
		if len(files) > 5 {
			files = append(files[:5:5], "…")
		}
		out = append(out, Item{
			Ref:    "env:" + name,
			Kind:   "env",
			Name:   name,
			Detail: files,
		})
	}
	return out
}

func collect(root, path string, re *regexp.Regexp, into map[string][]string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		name := m[1]
		if name == "" {
			continue
		}
		r := rel(root, path)
		if !contains(into[name], r) {
			into[name] = append(into[name], r)
		}
	}
}

func contains(hay []string, needle string) bool {
	for _, s := range hay {
		if s == needle {
			return true
		}
	}
	return false
}
