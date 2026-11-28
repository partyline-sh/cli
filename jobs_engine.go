package main

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"partyline.sh/partyline/internal/jobs"
)

// Without write-worktree, codex's read-only mode cannot grant the result
// directory as an additional writable root. Claude permission rules do not
// provide an OS sandbox for arbitrary commands. Refuse both cases explicitly.
func jobsEngineSupported(d jobs.Definition) error {
	for _, c := range d.Job.Capabilities {
		switch c {
		case jobs.CapReadRepo, jobs.CapWriteWorktree, jobs.CapNetwork, jobs.CapFull:
		default:
			return fmt.Errorf("%w: unknown capability %q", jobs.ErrUnsupported, c)
		}
	}
	if d.Job.Engine != "codex" && d.Job.Engine != "claude" {
		return jobs.ErrUnsupported
	}
	if d.Has(jobs.CapFull) {
		return nil
	}
	if d.Job.Engine == "codex" && d.Has(jobs.CapWriteWorktree) {
		return nil
	}
	return fmt.Errorf("%w: %s requires %s", jobs.ErrUnsupported, d.Job.Engine, map[string]string{"codex": "write-worktree (read-only cannot write results)", "claude": "full (no command filesystem sandbox)"}[d.Job.Engine])
}

// paths are result directory, worktree and original checkout. Check has no run
// directories yet; Start builds the final command after Store.Prepare.
func jobsEngineCommand(d jobs.Definition, paths ...string) (*exec.Cmd, error) {
	if err := jobsEngineSupported(d); err != nil {
		return nil, err
	}
	resultDir := ""
	if len(paths) > 0 {
		resultDir = paths[0]
	}
	if d.Job.Engine == "claude" {
		return exec.Command("claude", "-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions", "--add-dir", resultDir), nil
	}
	args := []string{"exec", "--json", "--color", "never", "--ignore-user-config", "--ignore-rules", "--strict-config", "-c", `approval_policy="never"`}
	if d.Has(jobs.CapFull) {
		args = append(args, "--sandbox", "danger-full-access")
	} else {
		args = append(args, "--sandbox", "workspace-write", "--add-dir", resultDir,
			"-c", fmt.Sprintf("sandbox_workspace_write.network_access=%t", d.Has(jobs.CapNetwork)),
			"-c", "sandbox_workspace_write.writable_roots=[]",
			"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
			"-c", "sandbox_workspace_write.exclude_tmpdir_env_var=true",
			"-c", `web_search="disabled"`)
		// Ignore user customizations and mark both git trust roots untrusted so
		// project MCP servers/hooks cannot escape the command sandbox.
		var projects []string
		for i, path := range paths {
			if i == 0 {
				continue
			}
			projects = append(projects, strconv.Quote(path)+`={trust_level="untrusted"}`)
		}
		if len(projects) > 0 {
			args = append(args, "-c", "projects={"+strings.Join(projects, ",")+"}")
		}
	}
	args = append(args, "-")
	return exec.Command("codex", args...), nil
}

// Older engines must fail preflight instead of accepting a job whose isolation
// switches they do not understand. Help is local and does not make a model call.
func jobsCheckEngineCLI(engine, path string) error {
	args := []string{"--help"}
	required := []string{"--output-format", "--verbose", "--dangerously-skip-permissions", "--add-dir"}
	if engine == "codex" {
		args = []string{"exec", "--help"}
		required = []string{"--json", "--sandbox", "--add-dir", "--ignore-user-config", "--ignore-rules", "--strict-config"}
	}
	out, err := jobsProcessOutput(path, args...)
	if err != nil {
		return fmt.Errorf("%w: %s help: %v", jobs.ErrUnsupported, engine, err)
	}
	for _, flag := range required {
		if !strings.Contains(string(out), flag) {
			return fmt.Errorf("%w: %s lacks %s", jobs.ErrUnsupported, engine, flag)
		}
	}
	return nil
}
