package main

import (
	"os"
	"strings"
	"testing"
)

// The fixture the boundary screens are tested on: one boundary with one folder, a session in it,
// and sessions elsewhere (one started above the boundary's folder, one an engine with no read
// block, one whose read block needs a restart).

const (
	fixFolder = "/work/billing"
	fixOther  = "/work/notes"
)

func fixGroups() []boundaryGroup {
	return []boundaryGroup{{Name: "FINANCE", Engines: []string{"claude", "opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large",
		Folders: []boundaryFolder{{ID: "0123456789abcdef0123456789abcdef", Path: fixFolder}}}}
}

const fixClaudeID = "11111111-2222-3333-4444-555555555555"

func fixItems() []tmuxMenuItem {
	in := boundaryMark{in: true, path: fixFolder, group: fixFolder, label: "FINANCE", allows: "acme/secure-*", model: "acme/secure-large"}
	items := []tmuxMenuItem{
		{label: "billing api", key: "1", num: "1", paneID: "%1", engine: "claude", argv: []string{"claude"}, dir: fixFolder + "/api", model: "acme/secure-large", launchModel: "acme/secure-large", nativeID: "aaaaaaaa-2222-3333-4444-555555555555", status: "waiting", bound: in},
		{label: "notes", key: "2", num: "2", paneID: "%2", engine: "claude", argv: []string{"claude"}, dir: fixOther, model: "acme/secure-small", nativeID: fixClaudeID},
		{label: "work above", key: "3", num: "3", paneID: "%3", engine: "codex", argv: []string{"codex"}, dir: "/work", model: "acme/standard", nativeID: "bbbbbbbb-2222-3333-4444-555555555555", boundNote: "started above FINANCE · read-blocked"},
		{label: "opencode notes", key: "4", num: "4", paneID: "%4", engine: "opencode", argv: []string{"opencode"}, dir: fixOther + "/sub", model: "acme/standard", sessKey: "ses_abc"},
		{label: "old codex", key: "5", num: "5", paneID: "%5", engine: "codex", argv: []string{"codex"}, dir: "/work/old", model: "acme/standard", stale: true, staleFor: []string{fixFolder}, boundNote: "restart to block"},
	}
	return append(items, tmuxCommandItems("ptln")...)
}

// checkGolden compares a screen with its golden file, written with -update-loops-tab.
func checkGolden(t *testing.T, name string, m menuModel) string {
	t.Helper()
	got := menuSnapshot(m)
	golden := "testdata/" + name + ".golden"
	if *updateLoopsTab {
		_ = os.WriteFile(golden, []byte(got), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (generate with -update-loops-tab)", err)
	}
	if got != string(want) {
		t.Errorf("%s changed:\n%s", golden, got)
	}
	if n := strings.Count(got, "\n") + 1; n > m.h {
		t.Errorf("%s: %d lines, taller than the popup", name, n)
	}
	return got
}
