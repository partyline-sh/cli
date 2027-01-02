package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A repository made with a separate git directory is declared from its working tree, which git
// cannot name from the repository. The working tree is in the boundary and is kept from a
// session outside it, with the git directory, in what each engine's read block is built from.
func TestSeparateGitDirWorkingTreeIsProtected(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := resolveDir(t.TempDir())
	store, tree := filepath.Join(base, "store"), filepath.Join(base, "tree")
	gitIn(t, base, "init", "-q", "--separate-git-dir="+store, tree)
	if err := os.WriteFile(filepath.Join(tree, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errText := runBoundary("", "add", tree, "--engines", "codex", "--models", "acme/secure-*"); errText != "" {
		t.Fatal(out, errText)
	}
	if b, err := boundaryFor(filepath.Join(tree, "sub")); err != nil || b == nil {
		t.Fatalf("the working tree is not in its boundary: %v %v", b, err)
	}
	paths, err := protectedPaths()
	if err != nil || !slices.Contains(paths, tree) || !slices.Contains(paths, store) {
		t.Fatalf("kept from a session outside: %v, %v; want the working tree %s and the git directory %s", paths, err, tree, store)
	}
	// As a session started elsewhere gets it: the Claude settings deny the working tree.
	outside := t.TempDir()
	kept, err := sessionProtectedPaths(Spec{Argv: []string{"claude"}, Dir: outside})
	if err != nil || !slices.Contains(kept, tree) {
		t.Fatalf("a session outside is kept from %v, %v", kept, err)
	}
	settings, err := claudeBlockSettings("darwin", "", kept)
	if err != nil || !strings.Contains(settings, "Read(/"+tree+"/**)") {
		t.Fatalf("the claude block does not deny the working tree: %s %v", settings, err)
	}
	// A session inside the working tree keeps its own files.
	if own, err := sessionProtectedPaths(Spec{Argv: []string{"codex"}, Dir: tree}); err != nil || len(own) != 0 {
		t.Fatalf("a session inside is kept from %v, %v", own, err)
	}
}

// Text outlives its folder. A worktree of a boundary repository is removed: a message posted
// from it, and a delivery collected from it, are still the boundary's, in every reader. Only
// `ptln boundary rm` ends that.
func TestRemovedWorktreeIsStillInsideItsBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-boundary-seen-unused")
	repo := resolveDir(initRepo(t))
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	early, late := filepath.Join(filepath.Dir(repo), "early-tree"), filepath.Join(filepath.Dir(repo), "late-tree")
	gitIn(t, repo, "worktree", "add", "-q", early)
	if err := withChatLock(func(r *chatRoom) error {
		r.Members = []chatMember{{Key: "k-early", Name: "#1 claude", Engine: "claude"}, {Key: "k-late", Name: "#2 claude", Engine: "claude"}, {Key: "k-other", Name: "#3 codex", Engine: "codex"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prev := chatSelfDirs
	t.Cleanup(func() { chatSelfDirs = prev })
	from := func(key, dir, text string) {
		t.Helper()
		chatSelfDirs = func() []string { return []string{dir} }
		if err := chatSendFrom([]string{key}, text); err != nil {
			t.Fatal(err)
		}
	}
	const one, two = "the first secret line", "the second secret line"
	from("k-early", filepath.Join(early, "src"), one) // posted before the boundary exists
	if out, errText := runBoundary("", "add", repo, "--engines", "claude", "--models", "acme/secure-*"); errText != "" {
		t.Fatal(out, errText)
	}
	// A worktree made after the declaration, seen once (as any read or launch sees it).
	gitIn(t, repo, "worktree", "add", "-q", late)
	if b, err := boundaryFor(late); err != nil || b == nil {
		t.Fatal(b, err)
	}
	post(t, chatMessage{From: "k-late", Name: "#2 claude", Text: two, Dir: filepath.Join(late, "deep", "er")})
	post(t, chatMessage{From: "you", Name: "you", Text: "still here?"})

	gitIn(t, repo, "worktree", "remove", "--force", early)
	gitIn(t, repo, "worktree", "remove", "--force", late)
	gitIn(t, repo, "worktree", "prune")
	readers := func() string {
		t.Helper()
		var history bytes.Buffer
		if err := chatRecall([]string{"--limit", "50"}, &history); err != nil {
			t.Fatal(err)
		}
		chatSelfDirs = func() []string { return []string{t.TempDir()} }
		var replay strings.Builder
		for _, m := range remoteChatTail(chatForOthers(readChat())) {
			replay.WriteString(m.Text + "\n")
		}
		return history.String() + chatReadFor([]string{"k-other"}) + replay.String()
	}
	if got := readers(); strings.Contains(got, one) || strings.Contains(got, two) || !strings.Contains(got, "still here?") {
		t.Fatalf("after the worktrees were removed a reader got their text:\n%s", got)
	}
	for _, origin := range []string{filepath.Join(early, "src"), late, filepath.Join(late, "never", "asked")} {
		if ok, err := remoteOriginOutside(origin); ok || err != nil {
			t.Errorf("a delivery from %s may leave for the phone: %v %v", origin, ok, err)
		}
		if b, err := boundaryFor(origin); err != nil || b == nil || b.Path != repo {
			t.Errorf("%s is no longer in its boundary: %v %v", origin, b, err)
		}
	}
	out, _ := runBoundary("", "check", early)
	if !strings.Contains(out, "was seen inside that boundary") {
		t.Errorf("check does not say why a removed worktree is inside:\n%s", out)
	}
	// Removing the boundary ends it.
	if out, errText := runBoundary("", "rm", repo); errText != "" {
		t.Fatal(out, errText)
	}
	if b, err := boundaryFor(early); b != nil || err != nil {
		t.Fatalf("after rm: %v %v", b, err)
	}
	if got := readers(); !strings.Contains(got, one) {
		t.Fatalf("after rm the room is read whole again:\n%s", got)
	}
}
