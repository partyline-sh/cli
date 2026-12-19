package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What putting a session in a boundary does to every open session: in its folder, allowed ones
// restart on their conversation and model, others close; elsewhere, blockable engines restart
// for the read block and the rest are noted; a session whose conversation cannot be resumed is
// left running, never restarted on a new one; a chosen session the boundary would not allow
// refuses the whole step, and nothing is switched to another engine or model.
func TestBoundaryPlan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := fixGroups()[0]
	in := fakeMember(fixOther, g)
	rows := fixItems()
	plan := boundaryPlanFor(rows[1], g, fixOther, rows, in)
	var got []string
	for _, s := range plan.steps {
		got = append(got, string(s.kind)+" "+s.it.num+" "+s.model+" | "+s.why)
	}
	want := []string{
		"restart 2 acme/secure-small | same conversation, on acme/secure-small", // the chosen one, first
		"block 1 acme/secure-large | same conversation, on acme/secure-large",   // another boundary's folder: still kept from this one
		"block 3 acme/standard | same conversation, on acme/standard",
		"close 4  | acme/standard is not on FINANCE's model list",
		"stale 5 acme/standard | its conversation id is not known: left running, can read this folder until restarted",
	}
	if plan.refuse != "" || plan.folder != fixOther || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plan (refuse %q):\n%s", plan.refuse, strings.Join(got, "\n"))
	}

	// The chosen session refused: by engine, by model, and when its model is not known.
	for _, c := range []struct {
		it   tmuxMenuItem
		want string
	}{
		{rows[2], "codex is not allowed in FINANCE"},
		{rows[3], "acme/standard is not on FINANCE's model list"},
	} {
		if p := boundaryPlanFor(c.it, g, fixOther, rows, in); p.refuse != c.want || len(p.steps) != 0 {
			t.Errorf("%s: refuse %q, %d steps", c.it.label, p.refuse, len(p.steps))
		}
	}
	// Its model not known: refused where the boundary has no default model to start it on.
	nodefault := g
	nodefault.DefaultModel = ""
	if p := boundaryPlanFor(tmuxMenuItem{paneID: "%9", engine: "claude", dir: fixOther}, nodefault, fixOther, rows, in); p.refuse != "model unknown: its model is not known here, and FINANCE has no default model to start it on" {
		t.Errorf("model unknown: refuse %q", p.refuse)
	}

	// In the folder, allowed but not resumable: left running. An engine with no read block
	// elsewhere is noted. A shell is left out.
	extra := append(rows[:2:2],
		tmuxMenuItem{label: "no id", num: "6", paneID: "%6", engine: "claude", dir: fixOther + "/x", launchModel: "acme/secure-large"},
		tmuxMenuItem{label: "gem", num: "7", paneID: "%7", engine: "gemini", dir: "/elsewhere"},
		tmuxMenuItem{label: "sh", num: "8", paneID: "%8", engine: "zsh", dir: fixOther})
	got = nil
	for _, s := range boundaryPlanFor(rows[1], g, fixOther, extra, in).steps {
		got = append(got, string(s.kind)+" "+s.it.num)
	}
	if strings.Join(got, ",") != "restart 2,block 1,keep 6,note 7" {
		t.Fatalf("steps %v", got)
	}
}

// A folder's sessions are the ones membership will put in it once it has joined: under it, in
// another working tree of its repository, in a temporary copy of it; not one in a folder of
// another boundary nested inside it (the nearest folder decides), nor one above or beside it.
func TestBoundaryPlanMembershipIsTheRealOne(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	root := resolveDir(repo)
	tree := filepath.Join(resolveDir(t.TempDir()), "tree")
	gitT(t, root, "worktree", "add", "-q", "-b", "side", tree)
	inner := filepath.Join(root, "inner")
	if err := os.MkdirAll(filepath.Join(inner, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: inner, Label: "tight", Engines: []string{"claude"}, Models: []string{"acme/secure-*"}})
	if err := withBoundaryLock(func() error {
		set, _ := readBoundarySet()
		return saveBoundaryGroups(append(set.groups, boundaryGroup{Name: "loose", Engines: []string{"claude"}, Models: []string{"*"}}))
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := takeSnapshot(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Cleanup()
	in := boundaryJoinMember(root, boundaryGroup{Name: "loose"})
	for dir, want := range map[string]bool{root: true, filepath.Join(root, "memory"): true, tree: true, filepath.Join(tree, "x"): true, snap.Dir: true,
		inner: false, filepath.Join(inner, "deep"): false, filepath.Dir(root): false, t.TempDir(): false, "": false} {
		if got, err := in(dir); got != want || err != nil {
			t.Errorf("in(%q) = %v, %v", dir, got, err)
		}
	}
}

// A restart keeps every flag and the conversation; an engine or a session partyline cannot put
// back on its conversation is not restarted, and says why.
func TestBoundaryResumeArgv(t *testing.T) {
	id := "11111111-2222-3333-4444-555555555555"
	for _, c := range []struct {
		engine string
		argv   []string
		key    string
		want   string
		why    string
	}{
		{"claude", []string{"claude", "--dangerously-skip-permissions"}, id, "claude --dangerously-skip-permissions --resume " + id, ""},
		{"claude", []string{"claude", "--resume", "old", "--model", "x"}, id, "claude --model x --resume " + id, ""},
		{"claude", []string{"claude", "--continue", "--session-id=" + id}, id, "claude --resume " + id, ""},
		{"claude", []string{"claude"}, "new-claude-1", "", "its conversation id is not known"},
		{"codex", []string{"codex", "--yolo"}, id, "codex resume " + id + " --yolo", ""},
		{"codex", []string{"codex", "resume", id, "--yolo"}, id, "codex resume " + id + " --yolo", ""},
		// The conversation is the recorded id only: a command resuming another is not reused.
		{"codex", []string{"codex", "resume", "--last"}, id, "", "its command resumes the last conversation, which may not be this one (cannot resume this conversation)"},
		{"codex", []string{"codex", "resume", "22222222-2222-3333-4444-555555555555"}, id, "", "its command resumes another conversation, 22222222-2222-3333-4444-555555555555 (cannot resume this conversation)"},
		{"codex", []string{"codex", "resume"}, id, "", "its command resumes a conversation chosen when it started (cannot resume this conversation)"},
		{"codex", []string{"codex", "-m", "acme/x", "fix the bug"}, id, "codex resume " + id + " -m acme/x", ""},
		// A prompt on the command line is not sent again; --resume goes before any --.
		{"claude", []string{"claude", "--model", "x", "fix the bug"}, id, "claude --model x --resume " + id, ""},
		{"claude", []string{"claude", "--add-dir", "/a", "/b", "--verbose", "--", "fix", "it"}, id, "claude --add-dir /a /b --verbose --resume " + id, ""},
		{"claude", []string{"claude", "--resume", "old", "--fork-session"}, id, "claude --resume " + id, ""},
		{"claude", []string{"claude", "--resume", "--fork-session", "-c"}, id, "claude --resume " + id, ""},
		{"claude", []string{"claude", "--mystery", "word"}, id, "", "its command has --mystery, a flag partyline does not know, followed by word, which it cannot tell from a prompt"},
		{"claude", []string{"claude", "--debug", "api"}, id, "", "its command has --debug api, and partyline cannot tell whether api is that flag's value or a prompt"},
		{"opencode", []string{"opencode"}, "ses_abc", "opencode --session ses_abc", ""},
		{"opencode", []string{"opencode", "--session", "ses_abc"}, "ses_abc", "opencode --session ses_abc", ""},
		{"opencode", []string{"opencode"}, "", "", "its opencode session id is not known"},
		{"gemini", []string{"gemini"}, id, "", "partyline cannot resume a gemini conversation"},
	} {
		got, why := boundaryResumeArgv(c.engine, c.argv, c.key)
		if strings.Join(got, " ") != c.want || why != c.why {
			t.Errorf("%v with %q: %q, %q", c.argv, c.key, strings.Join(got, " "), why)
		}
	}
	// The confirmation reads the command the pane recorded, so it never says "same conversation"
	// for one that would resume another; opencode's model is its project file's.
	if note, ok := restartNote(tmuxMenuItem{engine: "codex", argv: []string{"codex", "resume", "--last"}, nativeID: id}, ""); ok || !strings.Contains(note, "cannot resume this conversation") {
		t.Errorf("codex resume --last: %q %v", note, ok)
	}
	if note, _ := restartNote(tmuxMenuItem{engine: "opencode", argv: []string{"opencode"}, sessKey: "ses_abc"}, "acme/old"); note != "same conversation, on the model its opencode.json names" {
		t.Errorf("opencode: %q", note)
	}
	// The spec keeps its folder, label and key, and is put on the model it is on.
	sp, err := boundaryRestartSpec(Spec{Label: "notes", Key: id, Argv: []string{"claude"}, Dir: "/work/notes"}, tmuxMenuItem{engine: "claude", nativeID: id}, "acme/secure-small")
	if err != nil || sp.LaunchModel != "acme/secure-small" || sp.Dir != "/work/notes" || sp.Key != id || !strings.Contains(strings.Join(sp.Argv, " "), "--resume "+id) {
		t.Fatalf("restart spec %+v %v", sp, err)
	}
}
