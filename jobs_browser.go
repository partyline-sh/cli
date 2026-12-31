package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// Chromium applies a separate macOS sandbox to its child processes. Test that
// Seatbelt can nest inside the job's profile before starting Chromium.
const jobsBrowserSandboxProbe = `if ! /usr/bin/sandbox-exec -p '(version 1)(allow default)(deny file-write*)' /usr/bin/true; then
  echo 'PTLN_BROWSER_UNAVAILABLE: the macOS job sandbox cannot apply Chromium child process sandboxes' >&2
  exit 1
fi
`

func jobsReadBrowserScript(repo, path string) ([]byte, error) {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.FromSlash(path), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("browser-check must be a regular file")
	}
	return io.ReadAll(f)
}

func jobsPinnedBrowserScript(repo, head string, d jobs.Definition) ([]byte, error) {
	path := d.Job.BrowserCheck
	b, err := jobsProcessOutput("git", "-C", repo, "ls-tree", head, "--", path)
	if err != nil || (!strings.HasPrefix(string(b), "100644 blob ") && !strings.HasPrefix(string(b), "100755 blob ")) {
		return nil, errors.New("browser-check must be a regular file at the scheduled commit")
	}
	b, err = jobsProcessOutput("git", "-C", repo, "show", head+":"+path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != d.BrowserCheckSHA256 {
		return nil, errors.New("browser-check at the scheduled commit does not match the approved script")
	}
	return b, nil
}

func jobsHostBrowser() string {
	path := strings.TrimSpace(os.Getenv("PARTYLINE_TEST_CHROME"))
	if !filepath.IsAbs(path) || strings.Contains(path, "/Google Chrome.app/") || filepath.Base(path) == "Google Chrome" {
		return ""
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil || strings.Contains(path, "/Google Chrome.app/") || filepath.Base(path) == "Google Chrome" {
		return ""
	}
	return path
}

func jobsHostBrowserProbe(ctx context.Context, root, home, browser string, sandbox bool) bool {
	if browser == "" {
		return false
	}
	dir, err := os.MkdirTemp(root, ".browser-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", browserFixture)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "PARTYLINE_TEST_CHROME=" + browser}
	if sandbox {
		runDir := filepath.Join(dir, "run")
		scratch := filepath.Join(runDir, "scratch")
		bin := filepath.Join(runDir, "bin")
		result := filepath.Join(runDir, "result")
		worktree := filepath.Join(dir, "worktree")
		codex := filepath.Join(scratch, "codex-home")
		for _, path := range []string{codex, filepath.Join(scratch, "tmp"), bin, result, worktree} {
			if os.MkdirAll(path, 0700) != nil {
				return false
			}
		}
		engine, err := exec.LookPath("codex")
		if err != nil {
			return false
		}
		ptln, err := os.Executable()
		if err != nil {
			return false
		}
		profile, err := jobsSandboxProfile(home, worktree, result, scratch, codex, bin, engine, ptln, jobsSandboxOptions{Browser: browser})
		if err != nil {
			return false
		}
		cmd.Path = "/usr/bin/sandbox-exec"
		cmd.Args = []string{cmd.Path, "-p", profile, "/bin/sh", "-c", jobsBrowserSandboxProbe + browserFixture}
		cmd.Env = jobsSandboxEnv(os.Environ(), scratch, browser)
		cmd.Dir = worktree
	}
	return jobsBrowserReceipt(cmd, "PTLN_BROWSER_READY", io.Discard) == nil
}

func jobsBrowserScript(fixture string, script []byte) string {
	return "set -e\n(\n" + fixture + "\n)\n" +
		"export PARTYLINE_TEST_CHROME=\"${PARTYLINE_TEST_CHROME:-${CHROME:-}}\"\n" + string(script)
}

func jobsBrowserReceipt(cmd *exec.Cmd, marker string, log io.Writer) error {
	var tail tailBuffer
	cmd.Stdout = io.MultiWriter(log, &tail)
	cmd.Stderr = log
	groupSpawn(cmd)
	err := cmd.Run()
	if cmd.Process != nil && groupAlive(cmd.Process.Pid) {
		jobsStopProcessGroup(cmd.Process.Pid, nil, true, log)
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(tail.String(), "\n") {
		if strings.TrimSpace(line) == marker {
			return nil
		}
	}
	return errors.New("missing browser verification receipt")
}

func jobsRunBrowserVerification(ctx context.Context, stop <-chan os.Signal, dir string, run jobs.Run, l jobsLaunch, engine *exec.Cmd, log io.Writer) (bool, error, jobs.State, string) {
	type outcome struct {
		err       error
		uncertain bool
	}
	verifyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan outcome, 1)
	go func() {
		err, uncertain := jobsVerifyBrowser(verifyCtx, dir, run, l, engine, log)
		done <- outcome{err, uncertain}
	}()
	var result outcome
	var stopped bool
	select {
	case <-stop:
		stopped = true
		cancel()
		result = <-done
	case result = <-done:
		select {
		case <-stop:
			stopped = true
		default:
		}
	}
	switch {
	case result.uncertain:
		return false, result.err, jobs.Unknown, "browser container termination requires reconciliation"
	case stopped:
		return false, result.err, jobs.Stopped, "stopped during browser verification"
	case ctx.Err() != nil:
		return false, result.err, jobs.TimedOut, "deadline exceeded during browser verification"
	default:
		return result.err == nil, result.err, "", ""
	}
}

// Run the approved harness independently of the model and its result file.
func jobsVerifyBrowser(ctx context.Context, dir string, run jobs.Run, l jobsLaunch, engine *exec.Cmd, log io.Writer) (err error, uncertain bool) {
	if err := boundaryAllowsLaunch(&Spec{Run: "job", Label: "job " + run.JobID, Dir: l.Repo}); err != nil {
		return err, false
	}
	if err := codexJobRefused(l.Engine, run.JobID); err != nil {
		return err, false
	}
	script, err := os.ReadFile(filepath.Join(dir, "browser-check.sh"))
	if err != nil {
		return err, false
	}
	var cmd *exec.Cmd
	if l.ClusterImage != "" {
		var remove func() error
		cmd, remove, err = clusterLinuxBrowserCommand(ctx, dir, run, l, script)
		if err != nil {
			return err, false
		}
		defer func() {
			if cleanupErr := remove(); cleanupErr != nil {
				err, uncertain = cleanupErr, true
			}
		}()
	} else {
		// The harness also runs with fixture adapters that have no engine scratch.
		// Linux mktemp fails if the explicitly supplied TMPDIR is missing.
		if err := os.MkdirAll(filepath.Join(dir, "scratch", "tmp"), 0700); err != nil {
			return err, false
		}
		cmd = exec.CommandContext(ctx, "/bin/sh", "-s")
		cmd.Env = jobsSandboxEnv(engine.Env, filepath.Join(dir, "scratch"), l.Browser)
		cmd.Env = append(cmd.Env, "PTLN_JOB_RESULT_DIR="+run.ResultDir)
		cmd.Dir = l.Worktree
		harness := jobsBrowserScript(browserFixture, script)
		if engine.Path == "/usr/bin/sandbox-exec" {
			cmd.Path = engine.Path
			cmd.Args = append(append([]string(nil), engine.Args[:3]...), cmd.Args...)
			harness = jobsBrowserSandboxProbe + harness
		}
		cmd.Stdin = strings.NewReader(harness)
	}
	return jobsBrowserReceipt(cmd, "PTLN_BROWSER_VERIFIED", log), false
}
