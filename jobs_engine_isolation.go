package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Keep setup independent of starting sandbox-exec so the supervisor's exact
// argv, environment and private files can also be verified on Linux.
func jobsIsolateCodexCommand(home, dir, result string, cmd *exec.Cmd, log io.Writer, options jobsSandboxOptions) (func() bool, error) {
	scratch := filepath.Join(dir, "scratch")
	codexHome := filepath.Join(scratch, "codex-home")
	tmp := filepath.Join(scratch, "tmp")
	if err := os.MkdirAll(tmp, 0700); err != nil {
		return nil, err
	}
	authHome := filepath.Join(home, ".codex")
	for _, kv := range cmd.Env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && strings.TrimSpace(v) != "" {
			authHome = strings.TrimSpace(v)
		}
	}
	original, err := jobsPrepareCodexHome(authHome, codexHome)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(codexHome)
	if err != nil {
		_ = os.Remove(filepath.Join(codexHome, "auth.json"))
		return nil, err
	}
	finish := func() bool {
		defer root.Close()
		return jobsFinishCodexHome(root, original, log)
	}
	profile, err := jobsSandboxProfile(home, cmd.Dir, result, scratch, codexHome, filepath.Join(dir, "bin"), cmd.Path, filepath.Join(dir, "bin", "ptln"), options)
	if err != nil {
		finish()
		return nil, err
	}
	// Shared git metadata can contain credentials. Give tools an empty config
	// and disable Go VCS stamping rather than opening the original repository.
	gitConfig := filepath.Join(scratch, "gitconfig")
	if err := os.WriteFile(gitConfig, nil, 0600); err != nil {
		finish()
		return nil, err
	}
	clean := []string{}
	// This deliberately excludes proxies (which may embed credentials), custom
	// CA paths, startup hooks and cloud credentials. See the Jobs environment docs.
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "TERM=") {
			clean = append(clean, kv)
		}
	}
	cmd.Env = append(clean, "HOME="+scratch, "CODEX_HOME="+codexHome, "TMPDIR="+tmp,
		"GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1", "GOFLAGS=-buildvcs=false")
	cmd.Args = append([]string{"/usr/bin/sandbox-exec", "-p", profile, cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/usr/bin/sandbox-exec"
	return finish, nil
}
