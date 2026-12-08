package engine

import (
	"os"
	"path/filepath"
	"strings"
)

// The directories an engine's own command line names besides the one it is started in.
//
// Each entry in Spec.DirFlags and Spec.DirArgs was read from that CLI's --help:
//
//	claude 2.1.337       --add-dir <directories...>  "More directories Claude can access"
//	codex-cli 0.174.0    -C, --cd <DIR>  "use the specified directory as its working root"
//	                     --add-dir <DIR>  "directories that should be writable"
//	opencode 2.4.4       opencode <subcommand> [flags] [<directory>]  "Directory to start OpenCode in"
//	gemini 0.45.2        --include-directories  "Additional directories to include in the workspace"
//	antigravity (agy)    --add-dir  "Add a directory to the workspace (repeatable)"
//	prime-agent          --cwd <dir>  "Use a specific working directory"
//	goose                `goose session --help` lists none
//
// -w/--worktree (claude, codex, gemini) makes a worktree of the repository the engine is started
// in, which is the same repository. Flags that name a directory of plugins, policies or session
// files (claude --plugin-dir, gemini --policy, prime-agent --session-dir) are not listed: they
// are not where the engine works.

// SessionDirs is every directory argv names with those flags, resolved against dir (the folder
// the engine is started in). It reads generously: a flag that takes several directories gives
// every plain word after it, and for an engine that takes its directory as a plain word, every
// plain word that is a directory counts. A caller asking "may it work there?" loses nothing by a
// path that turns out to be something else.
func SessionDirs(program string, argv []string, dir string) []string {
	spec, known := ForProgram(program)
	if !known || len(argv) < 2 || (len(spec.DirFlags) == 0 && !spec.DirArgs) {
		return nil
	}
	var out []string
	add := func(value string) {
		for _, p := range strings.Split(value, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			out = append(out, filepath.Clean(p))
		}
	}
	taking := false // the words that follow belong to a directory flag
	for _, a := range argv[1:] {
		if a == "--" {
			taking = false
			continue
		}
		if !strings.HasPrefix(a, "-") {
			if taking {
				add(a)
			} else if spec.DirArgs {
				p := a
				if !filepath.IsAbs(p) {
					p = filepath.Join(dir, p)
				}
				if info, err := os.Stat(p); err == nil && info.IsDir() {
					add(a)
				}
			}
			continue
		}
		taking = false
		for _, f := range spec.DirFlags {
			switch {
			case a == f:
				taking = true
			case strings.HasPrefix(a, f+"="):
				add(a[len(f)+1:])
			case len(f) == 2 && len(a) > 2 && strings.HasPrefix(a, f): // -Cdir
				add(a[2:])
			}
		}
	}
	return out
}
