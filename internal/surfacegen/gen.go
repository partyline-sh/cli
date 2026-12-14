// Package surfacegen turns the declarations in internal/surface and internal/clispec, plus the
// extraction in internal/surfacescan, into the artifacts that used to be written by hand.
//
// WHY THIS EXISTS. Every artifact below is a restatement of something the code already knows, and
// each restatement has its own decay rate. The evidence is on disk: web/public/llms.txt was last
// touched on 5 July and still describes a three-feature product; the run-preset allowlist is
// duplicated between TypeScript and a Postgres CHECK constraint, and getting them out of step
// makes the endpoint 500 (constraint #195).
//
// The rule this package enforces: a file listed in Files() is OUTPUT. Editing it by hand is a CI
// failure, not a merge conflict waiting to happen — see Check(), wired into `make surface-check`.
//
// A generated artifact that is WRONG is worse than none, because it carries the authority of
// having been produced by a machine. So generation is deterministic (sorted input, no timestamps,
// no host paths), and every file carries a header saying where it came from and how to regenerate.
package surfacegen

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"partyline.sh/partyline/internal/surfacescan"
)

// installerPath is the curl|sh installer, the source of the copy the website serves.
const installerPath = "scripts/install.sh"

// File is one generated artifact: a repo-relative path and its full contents.
type File struct {
	Path string
	Body []byte
	// Mode is the file's permission bits; zero means 0644.
	//
	// THIS EXISTS BECAUSE A MISSING +x SILENTLY BROKE EVERY SELF-HOST INSTALL. The repo's
	// deploy/stack/init/00-bootstrap.sh is 100755, but the published copy went out 100644, so
	// Postgres logged "bad interpreter: Permission denied", SKIPPED it, and then reported healthy
	// — a database with no auth schema and no roles, behind a green health check. All 114
	// migrations then fail at 0001_core.sql line 11, exactly as that script's own header predicts.
	Mode os.FileMode
	// Partial: only a marked region of the file is generated; the rest is hand-written, so an
	// edit outside the region is not drift.
	Partial bool
}

// Roots names the trees generation reads. Repo is the CLI repository and is always present. Web
// is the website's checkout — web/ inside the monorepo today, its own repository after the split —
// and is empty when it is absent: the CLI's own artifacts (man page, docs/reference) must build
// and check without it, and only the website's artifacts (llms.txt, llms-full.txt) need it.
type Roots struct {
	Repo string
	Web  string
}

// DefaultRoots resolves the website root for a CLI checkout at repo: webRoot if given, else
// <repo>/web when that directory exists, else none.
func DefaultRoots(repo, webRoot string) Roots {
	r := Roots{Repo: repo, Web: webRoot}
	if r.Web == "" {
		if st, err := os.Stat(filepath.Join(repo, "web")); err == nil && st.IsDir() {
			r.Web = filepath.Join(repo, "web")
		}
	}
	return r
}

// webPath is a file under the website root, as a path relative to the repo root (Write and Check
// join every File.Path onto the repo root). Inside the monorepo that is "web/<sub>".
func (r Roots) webPath(sub string) string {
	p, err := filepath.Rel(r.Repo, filepath.Join(r.Web, filepath.FromSlash(sub)))
	if err != nil {
		return filepath.ToSlash(filepath.Join(r.Web, filepath.FromSlash(sub)))
	}
	return filepath.ToSlash(p)
}

// Files produces every artifact. Deterministic: the same trees always produce the same bytes,
// which is what lets Check() be a diff. Without a website root only the CLI's artifacts are
// produced, and they are byte-identical to the ones produced with it.
func Files(r Roots) ([]File, error) {
	s, err := surfacescan.Scan(r.Repo, r.Web)
	if err != nil {
		return nil, err
	}
	man, err := genManPage(r.Repo)
	if err != nil {
		return nil, err
	}
	files := []File{
		{Path: manPagePath, Body: man, Partial: true},
		{Path: "docs/reference/cli.md", Body: genCLIReference()},
		{Path: "docs/reference/environment.md", Body: genEnvReference(s)},
	}
	if r.Web != "" {
		// The concepts section of llms-full.txt is extracted from the docs pages, so a docs page
		// that has dropped a concept — or carries one nobody has verified — stops generation here
		// rather than shipping an artifact that is quietly missing the half a model most needs.
		concepts, err := loadConcepts(r)
		if err != nil {
			return nil, err
		}
		// The llms files carry hand-written prose alongside their generated lists, so generation
		// can fail for a second reason: a sentence naming a page that no longer exists stops the
		// build rather than shipping a confident lie to the one audience that cannot check.
		short, err := genLLMsShort(s)
		if err != nil {
			return nil, err
		}
		full, err := genLLMsFull(r.Repo, s, concepts)
		if err != nil {
			return nil, err
		}
		// The installer is the CLI's and lives with it; the website serves a copy at
		// partyline.sh/install.sh. The copy is the same bytes, with no banner: what is published
		// must be exactly what the installer tests ran.
		installer, err := os.ReadFile(filepath.Join(r.Repo, filepath.FromSlash(installerPath)))
		if err != nil {
			return nil, err
		}
		files = append(files,
			File{Path: r.webPath("public/llms.txt"), Body: short},
			File{Path: r.webPath("public/llms-full.txt"), Body: full},
			File{Path: r.webPath("public/install.sh"), Body: installer},
		)
	}
	// The server stack, its schema archive, its env reference and its licence copy were published
	// from here until the control plane was removed. There is nothing left to self-host.
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// Write emits every artifact, creating directories as needed. Returns the paths it changed, so a
// human running `make surface-gen` sees what moved rather than a silent success.
func Write(r Roots) ([]string, error) {
	root := r.Repo
	files, err := Files(r)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, f := range files {
		abs := filepath.Join(root, filepath.FromSlash(f.Path))
		mode := f.Mode
		if mode == 0 {
			mode = 0o644
		}
		if old, err := os.ReadFile(abs); err == nil && bytes.Equal(old, f.Body) {
			// SAME BYTES IS NOT SAME FILE. An early return here is what let 00-bootstrap.sh sit at
			// 0644 forever: its contents never changed, so the writer skipped it every run and the
			// missing +x was never corrected. Reconcile the mode before deciding nothing is stale.
			if st, err := os.Stat(abs); err == nil && st.Mode().Perm() != mode.Perm() {
				if err := os.Chmod(abs, mode); err != nil {
					return changed, err
				}
				changed = append(changed, f.Path)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return changed, err
		}
		if err := os.WriteFile(abs, f.Body, mode); err != nil {
			return changed, err
		}
		// WriteFile only applies the mode when it CREATES the file; an existing one keeps its own.
		if err := os.Chmod(abs, mode); err != nil {
			return changed, err
		}
		changed = append(changed, f.Path)
	}
	return changed, nil
}

// Check reports which generated files on disk disagree with what the declarations produce. This is
// the drift gate: it is the difference between "the reference is generated" as an aspiration and
// as a property CI enforces.
func Check(r Roots) ([]string, error) {
	root := r.Repo
	files, err := Files(r)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, f := range files {
		old, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil || !bytes.Equal(old, f.Body) {
			stale = append(stale, f.Path)
		}
	}
	return stale, nil
}

// header returns the do-not-edit banner in the given comment syntax. Every generated file starts
// with one: a reader who does not know this package exists still learns not to edit the file, and
// learns the one command that regenerates it.
func header(commentPrefix string) string {
	var b bytes.Buffer
	for _, line := range []string{
		"GENERATED — DO NOT EDIT.",
		"",
		"Source: internal/surface (vocabularies), internal/clispec (commands),",
		"        internal/surfacescan (routes, schema, environment).",
		"Regenerate: make surface-gen     Verify: make surface-check",
		"",
		"Hand edits are reverted by the next regeneration and fail CI in the meantime.",
		"To change what this says, change the declaration it is generated from.",
	} {
		if line == "" {
			fmt.Fprintf(&b, "%s\n", trimRight(commentPrefix))
			continue
		}
		fmt.Fprintf(&b, "%s %s\n", commentPrefix, line)
	}
	return b.String()
}

func trimRight(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}
