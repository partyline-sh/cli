package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"partyline.sh/partyline/internal/jobs"
)

// A seam for tests using fake engines; production never falls back to weaker isolation.
var jobsSandboxAvailable = func() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	info, err := os.Stat("/usr/bin/sandbox-exec")
	return err == nil && info.Mode()&0111 != 0
}

func jobsEngineSupported(d jobs.Definition) error {
	for _, c := range d.Job.Capabilities {
		switch c {
		case jobs.CapReadRepo, jobs.CapWriteWorktree, jobs.CapNetwork, jobs.CapWebSearch, jobs.CapFull:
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
		if !jobsSandboxAvailable() {
			return fmt.Errorf("%w: isolated Codex jobs require macOS sandbox-exec", jobs.ErrUnsupported)
		}
		if !d.Has(jobs.CapNetwork) {
			return fmt.Errorf("%w: on macOS, job isolation cannot withhold network; add the network capability and approve again", jobs.ErrUnsupported)
		}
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
	return jobsEngineArgs(d, paths...)
}

// jobsEngineArgs is shared by the host sandbox and the pinned Linux container.
func jobsEngineArgs(d jobs.Definition, paths ...string) (*exec.Cmd, error) {
	resultDir := ""
	if len(paths) > 0 {
		resultDir = paths[0]
	}
	if len(paths) > 2 { // a run's command, not the preflight: paths[2] is the job's checkout
		if err := boundaryAllowsLaunch(&Spec{Run: "job", Label: "job " + d.ID(), Dir: paths[2]}); err != nil {
			return nil, err
		}
		if err := codexJobRefused(d.Job.Engine, d.ID()); err != nil {
			return nil, err
		}
	}
	if d.Job.Engine == "claude" {
		args := []string{"-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions", "--add-dir", resultDir}
		if d.Job.Model != "" {
			args = append(args, "--model", d.Job.Model)
		}
		if len(paths) > 2 { // a run outside every data boundary: the same settings as a session
			var err error
			job := Spec{Run: "job", Label: "job " + d.ID(), Dir: paths[2]}
			if args, _, err = withReadBlock(job, append([]string{"claude"}, args...)); err != nil {
				return nil, err
			}
			if args, _, err = withMCPLimit(job, args); err != nil {
				return nil, err
			}
			args = args[1:]
		}
		return exec.Command("claude", args...), nil
	}
	args := []string{"exec", "--json", "--color", "never", "--ignore-user-config", "--ignore-rules", "--strict-config", "-c", `approval_policy="never"`}
	if d.Has(jobs.CapFull) {
		args = append(args, "--sandbox", "danger-full-access")
		if d.Has(jobs.CapWebSearch) {
			args = append(args, "-c", `web_search="live"`)
		}
	} else {
		mode := "disabled"
		if d.Has(jobs.CapWebSearch) {
			mode = "live"
		}
		args = append(args, "--dangerously-bypass-approvals-and-sandbox", "-c", "cli_auth_credentials_store=\"file\"", "-c", "web_search="+strconv.Quote(mode))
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
	if d.Job.Model != "" {
		args = append(args, "-m", d.Job.Model)
	}
	if len(paths) > 2 { // a run: held to the MCP limit like every launch (codex jobs are refused while a boundary exists)
		limited, _, err := withMCPLimit(Spec{Run: "job", Label: "job " + d.ID(), Dir: paths[2]}, append([]string{"codex"}, args...))
		if err != nil {
			return nil, err
		}
		args = limited[1:]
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
		// Live search uses the documented -c web_search="live" setting, so
		// --config is the required search flag; exec does not advertise --search.
		required = []string{"--json", "--sandbox", "--add-dir", "--dangerously-bypass-approvals-and-sandbox", "--config", "--ignore-user-config", "--ignore-rules", "--strict-config"}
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
