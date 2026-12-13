package main

import (
	"os"
	"strings"
	"testing"
)

// The website (web/), the phone app (mobile/) and the alert Worker (push/) move to their own
// repositories when the CLI is published on its own. Until then they are here and the tests that
// read them run; without them those tests skip, saying where the folder went, and the CLI's own
// checks still run.

// needWeb skips a test that reads the website's sources.
func needWeb(t *testing.T) {
	t.Helper()
	if !treePresent("web") {
		t.Skip("web/ not present: lives in partyline-sh/web")
	}
}

func treePresent(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// presentDocs drops the website's pages from a list of documents when web/ is absent, so a test
// that checks the man page and a docs page together still checks the man page.
func presentDocs(t *testing.T, paths ...string) []string {
	t.Helper()
	if treePresent("web") {
		return paths
	}
	var out []string
	for _, p := range paths {
		if strings.HasPrefix(p, "web/") {
			t.Logf("web/ not present: %s lives in partyline-sh/web, not checked", p)
			continue
		}
		out = append(out, p)
	}
	return out
}
