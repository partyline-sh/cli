package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Where a backlog item builds. An item records the checkout it was added from, or its brief was
// attached from, and the branch checked out there then; its loop starts in that checkout and
// nowhere else. A start never lands on whatever branch a checkout happens to be on now, and never
// on the repository's default branch: a loop's steps are committed where it runs.

// backlogPlace is the repository dir is in (its git common directory), the checkout dir belongs to
// (the worktree's top level, as git resolves it) and the branch checked out there, "" for none.
func backlogPlace(dir string) (repo, checkout, branch string, err error) {
	if repo, err = backlogRepo(dir); err != nil {
		return "", "", "", err
	}
	abs, _ := filepath.Abs(dir)
	if checkout, err = gitMem(abs, "rev-parse", "--show-toplevel"); err != nil {
		return repo, "", "", nil // a bare repository: no checkout to build in
	}
	return repo, checkout, checkoutBranch(checkout), nil
}

// checkoutBranch is the branch checked out at dir, also before its first commit; "" when detached.
func checkoutBranch(dir string) string {
	out, err := gitMem(dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// isDefaultBranch: branch is the repository's default branch, found as a review's base is
// (loopDefaultRefs): the remote's HEAD, or main or master. known is false when the repository has
// none of them (no origin/HEAD, and no main or master here or on origin): then nobody can say that
// branch is not the default one.
func isDefaultBranch(dir, branch string) (is, known bool) {
	for _, ref := range loopDefaultRefs(dir) {
		if ref == "" {
			continue
		}
		if _, err := gitMem(dir, "rev-parse", "--verify", "-q", ref+"^{commit}"); err == nil {
			known = true
		}
		if strings.TrimPrefix(ref, "origin/") == branch {
			is = true
		}
	}
	return is, known || is
}

// backlogCheckoutProblem is why it cannot start in its recorded checkout, "" when it can: the
// checkout is gone, is on another branch than when the item was added, is on the default branch,
// or has uncommitted changes.
func backlogCheckoutProblem(it backlogItem) string {
	if it.Checkout == "" {
		return fmt.Sprintf("no checkout is recorded for it; attach its brief from the checkout it should build in (`ptln loop backlog edit %s --brief <file>`)", it.ID)
	}
	if !backlogCheckoutThere(it) {
		return fmt.Sprintf("its checkout %s no longer exists", it.Checkout)
	}
	now := checkoutBranch(it.Checkout)
	switch {
	case now == "":
		return fmt.Sprintf("its checkout %s is on no branch (it was added on %s)", it.Checkout, orNone(it.Branch))
	case now != it.Branch:
		return fmt.Sprintf("its checkout %s is on %s, not on %s as when it was added", it.Checkout, now, orNone(it.Branch))
	}
	switch is, known := isDefaultBranch(it.Checkout, now); {
	case is:
		return fmt.Sprintf("its checkout %s is on %s, the repository's default branch; a backlog item does not build there: attach its brief from a worktree on its own branch", it.Checkout, now)
	case !known:
		return fmt.Sprintf("the default branch of its repository is not known (no origin/HEAD, and no main or master), so %s cannot be told from it; a backlog item does not build on the default branch", now)
	}
	// As `batch next` asks: memory/ and .ptln/ are not a step's work.
	if out, err := gitLoop(it.Checkout, append([]string{"status", "--porcelain", "--", "."}, snapshotExcludes...)...); err != nil || strings.TrimSpace(out) != "" {
		return fmt.Sprintf("its checkout %s has uncommitted changes", it.Checkout)
	}
	return ""
}

// backlogCheckoutThere: the recorded checkout is still a checkout of the item's repository.
func backlogCheckoutThere(it backlogItem) bool {
	if _, err := os.Stat(it.Checkout); it.Checkout == "" || err != nil {
		return false
	}
	repo, checkout, _, err := backlogPlace(it.Checkout)
	return err == nil && repo == it.Repo && checkout == it.Checkout
}

func orNone(branch string) string {
	if branch == "" {
		return "no branch"
	}
	return branch
}
