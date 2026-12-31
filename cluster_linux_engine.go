package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

var clusterImageDigest = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,200}@sha256:[a-f0-9]{64}$`)

func (n clusterNode) linuxImage() string {
	var image string
	if readJobsJSON(filepath.Join(n.dir, "linux-image.json"), &image) != nil || !clusterImageDigest.MatchString(image) {
		return ""
	}
	return image
}

type clusterLinuxProbe struct {
	browserRuntime string
	browserChecked time.Time
	browserReady   bool
}

func (n clusterNode) linuxEligible(d jobs.Definition, _ time.Time) bool {
	return clusterCheckLinuxEngine(n.dir, n.linuxImage(), d) == nil
}

func clusterCheckLinuxEngine(_ string, image string, d jobs.Definition) error {
	if !clusterImageDigest.MatchString(image) || d.Job.Engine != "codex" || (d.Job.State && d.Coordination.Mode != jobs.ModeLocalOnly) || d.Has(jobs.CapFull) || !d.Has(jobs.CapNetwork) || !d.Has(jobs.CapWriteWorktree) {
		return errors.New("Linux coordinated jobs need a worker-local digest-pinned Codex image, write-worktree and network approvals")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if _, err := clusterModelKey(home); err != nil {
		return err
	}
	if runtime.GOOS != "linux" || os.Getuid() <= 0 {
		return errors.New("scheduled Linux jobs require a non-root Linux worker")
	}
	docker, err := dockerBinary()
	if err != nil {
		return err
	}
	env, err := clusterDockerEnv(docker)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), containerPreflightTimeout)
	defer cancel()
	config, err := os.MkdirTemp("", "ptln-docker-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(config)
	check := exec.CommandContext(ctx, docker, "--config", config, "image", "inspect", image)
	check.Env = env
	if err := check.Run(); err != nil {
		return errors.New("scheduled Codex image is unavailable on the worker")
	}
	return nil
}

// Use a private empty client config. Docker can otherwise inject the user's
// configured proxy credentials into an engine container.
func clusterDockerEnv(docker string) ([]string, error) {
	all, err := dockerEnv(docker)
	if err != nil {
		return nil, err
	}
	var clean []string
	for _, v := range all {
		if strings.HasPrefix(v, "DOCKER_HOST=") || strings.HasPrefix(v, "DOCKER_API_VERSION=") || strings.HasPrefix(v, "PATH=") {
			clean = append(clean, v)
		}
	}
	return clean, nil
}
func clusterContainerBase(config string, uid, gid int) []string {
	return []string{"--config", config, "run", "--rm", "--pull=never", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=512", "--init", "--user", fmt.Sprintf("%d:%d", uid, gid), "--tmpfs", "/tmp:rw,nosuid,nodev,size=256m"}
}
func clusterContainerArgs(config, dir string, run jobs.Run, l jobsLaunch, uid, gid int, ptln string) ([]string, error) {
	if uid <= 0 || gid < 0 || (run.ClusterTask == "") != l.CoordinatorLocal || l.Engine != "codex" || (l.State && !l.CoordinatorLocal) || !clusterImageDigest.MatchString(l.ClusterImage) || !slices.Contains(l.Args, "--dangerously-bypass-approvals-and-sandbox") {
		return nil, errors.New("invalid coordinated container launch")
	}
	args, err := clusterRunContainer(config, dir, run, l, uid, gid, ptln, false)
	if err != nil {
		return nil, err
	}
	if l.State {
		args = append(args, "--env", "PTLN_JOB_STATE_IN", "--env", "PTLN_JOB_STATE_OUT")
	}
	args = append(args, "--env", "PTLN_JOB_TOKEN", "--env", "PTLN_JOB_RESULT_DIR", "--entrypoint=/usr/bin/timeout", l.ClusterImage, "--kill-after=5s", clusterContainerSeconds(l.Deadline), "/usr/local/bin/codex")
	return append(args, l.Args[1:]...), nil
}

// Bind only the live run's endpoint, then run the loopback adapter inside the
// same timeout and container as Codex.
func clusterModelContainerArgs(args []string, socket string) []string {
	entry := slices.Index(args, "--entrypoint=/usr/bin/timeout")
	args = slices.Insert(args, entry, "--mount", "type=bind,source="+socket+",target="+clusterModelSocket+",readonly")
	engine := slices.Index(args, "/usr/local/bin/codex")
	args[engine] = "/usr/local/bin/ptln"
	return slices.Insert(args, engine+1, "_job-model")
}

func clusterContainerSeconds(deadline time.Time) string {
	return fmt.Sprint(max(1, int(math.Ceil(time.Until(deadline).Seconds()))))
}

func clusterRunContainer(config, dir string, run jobs.Run, l jobsLaunch, uid, gid int, ptln string, browser bool) ([]string, error) {
	if uid <= 0 || gid < 0 || !clusterImageDigest.MatchString(l.ClusterImage) {
		return nil, errors.New("invalid coordinated container runtime")
	}
	label, cid := clusterContainerIdentity(run.ID, browser)
	args := append(clusterContainerBase(config, uid, gid), "--network=bridge", "--interactive", "--label", label, "--cidfile", filepath.Join(dir, cid))
	// Bind only the fresh worktree, result folder and ptln
	// executable. The daemon socket and worker identity stay outside the container.
	type mount struct {
		src, dst string
		ro       bool
	}
	mounts := []mount{
		{l.Worktree, l.Worktree, false}, {filepath.Join(dir, "gitfile"), filepath.Join(l.Worktree, ".git"), true}, {filepath.Join(dir, "snapshot.git"), "/run/partyline/git", true}, {run.ResultDir, run.ResultDir, browser}, {ptln, "/usr/local/bin/ptln", true},
	}
	if l.State {
		input := filepath.Join(l.Worktree, ".job-state")
		mounts = append(mounts, mount{input, input, true})
	}
	for _, m := range mounts {
		if !filepath.IsAbs(m.src) || strings.ContainsAny(m.src+m.dst, ",:\n\r") {
			return nil, errors.New("invalid container mount path")
		}
		resolved, err := filepath.EvalSymlinks(m.src)
		if err != nil || resolved != m.src {
			return nil, errors.New("container mount changed or unavailable")
		}
		bind := "type=bind,source=" + m.src + ",target=" + m.dst
		if m.ro {
			bind += ",readonly"
		}
		args = append(args, "--mount", bind)
	}
	return append(args, "--env", "HOME=/tmp", "--env", "PATH=/usr/local/bin:/usr/bin:/bin", "--env", "DO_NOT_TRACK=1", "--env", "GIT_CONFIG_NOSYSTEM=1", "--workdir", l.Worktree), nil
}

func clusterContainerIdentity(runID string, browser bool) (label, cid string) {
	if browser {
		return "sh.partyline.browser=" + runID, "browser-container.id"
	}
	return "sh.partyline.job=" + runID, "container.id"
}

func clusterLinuxBrowserProbe(ctx context.Context, root, image string, log io.Writer) error {
	if runtime.GOOS != "linux" || os.Getuid() == 0 || !clusterImageDigest.MatchString(image) {
		return errors.New("invalid coordinated browser probe runtime")
	}
	dir, err := os.MkdirTemp(root, ".browser-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	config, security, err := clusterBrowserDockerConfig(dir, filepath.Join(root, clusterBrowserSeccompFile))
	if err != nil {
		return err
	}
	docker, err := dockerBinary()
	if err != nil {
		return err
	}
	env, err := clusterDockerEnv(docker)
	if err != nil {
		return err
	}
	id := filepath.Base(dir)
	label, cid := clusterContainerIdentity(id, true)
	// The inner timeout bounds Chromium. Allow Docker extra time to mount and
	// start the container on a busy worker.
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	args := append(clusterContainerBase(config, os.Getuid(), os.Getgid()),
		security, "--network=none", "--label", label, "--cidfile", filepath.Join(dir, cid),
		"--env", "HOME=/tmp", "--env", "PATH=/usr/local/bin:/usr/bin:/bin", "--env", "DO_NOT_TRACK=1",
		"--entrypoint=/usr/bin/timeout", image, "--kill-after=2s", "12",
		"/bin/sh", "-c", browserFixture+"\n"+clusterBrowserSandboxCheck)
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = env
	probeErr := jobsBrowserReceipt(cmd, "PTLN_BROWSER_SANDBOX_VERIFIED", log)
	cleanupErr := clusterRemoveContainer(docker, config, dir, id, env, true)
	return errors.Join(probeErr, cleanupErr)
}

func clusterLinuxBrowserCommand(ctx context.Context, dir string, run jobs.Run, l jobsLaunch, script []byte) (*exec.Cmd, func() error, error) {
	docker, err := dockerBinary()
	if err != nil {
		return nil, nil, err
	}
	env, err := clusterDockerEnv(docker)
	if err != nil {
		return nil, nil, err
	}
	ptln, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	ptln, err = filepath.EvalSymlinks(ptln)
	if err != nil {
		return nil, nil, err
	}
	config, security, err := clusterBrowserDockerConfig(dir, l.BrowserSeccomp)
	if err != nil {
		return nil, nil, err
	}
	args, err := clusterRunContainer(config, dir, run, l, os.Getuid(), os.Getgid(), ptln, true)
	if err != nil {
		_ = os.RemoveAll(config)
		return nil, nil, err
	}
	args = append(args, security, "--env", "PTLN_JOB_RESULT_DIR="+run.ResultDir, "--entrypoint=/usr/bin/timeout", l.ClusterImage, "--kill-after=5s", clusterContainerSeconds(l.Deadline), "/bin/sh", "-s")
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(jobsBrowserScript(browserFixture+"\n"+clusterBrowserSandboxCheck, script))
	return cmd, func() error {
		defer os.RemoveAll(config)
		return clusterRemoveContainer(docker, config, dir, run.ID, env, true)
	}, nil
}

// A linked worktree's .git file points into the host checkout. Supply the
// approved commit and tree through a separate, read-only, depth-one repository
// with its own index, detached HEAD, empty hooks and no configured remotes.
func clusterGitSnapshot(ctx context.Context, dir, repo, head string) error {
	if !clusterCommit.MatchString(head) {
		return errors.New("invalid snapshot commit")
	}
	snapshot := filepath.Join(dir, "snapshot.git")
	git := func(args ...string) error {
		c := exec.CommandContext(ctx, "git", args...)
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + dir, "GIT_TERMINAL_PROMPT=0"}
		if err := c.Run(); err != nil {
			return fmt.Errorf("prepare isolated Git snapshot: %w", err)
		}
		return nil
	}
	// The scheduled HEAD is a full native object ID from the source repository.
	format := "sha1"
	if len(head) == 64 {
		format = "sha256"
	}
	if err := git("init", "--bare", "--template=", "--object-format="+format, snapshot); err != nil {
		return err
	}
	if err := git("--git-dir="+snapshot, "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--", repo, head); err != nil {
		return err
	}
	if err := git("--git-dir="+snapshot, "update-ref", "--no-deref", "HEAD", head); err != nil {
		return err
	}
	if err := git("--git-dir="+snapshot, "read-tree", head); err != nil {
		return err
	}
	if err := git("--git-dir="+snapshot, "config", "core.bare", "false"); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "gitfile"), []byte("gitdir: /run/partyline/git\n"), 0600)
}
func clusterIsolateLinux(home, dir string, run jobs.Run, l jobsLaunch, cmd *exec.Cmd, log io.Writer) (func() (bool, error), error) {
	job := Spec{Run: "job", Label: "job " + run.JobID, Dir: l.Repo}
	if err := boundaryAllowsLaunch(&job); err != nil {
		return nil, err
	}
	if err := codexJobRefused(l.Engine, run.JobID); err != nil {
		return nil, err
	}
	key, err := clusterModelKey(home)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "linux" || os.Getuid() <= 0 || cmd == nil {
		return nil, errors.New("invalid Linux job supervisor")
	}
	docker, err := dockerBinary()
	if err != nil {
		return nil, err
	}
	env, err := clusterDockerEnv(docker)
	if err != nil {
		return nil, err
	}
	config, err := os.MkdirTemp(dir, "docker-client-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(config)
		}
	}()
	ctx, cancel := context.WithDeadline(context.Background(), l.Deadline)
	defer cancel()
	if err = clusterGitSnapshot(ctx, dir, l.Repo, l.Head); err != nil {
		return nil, err
	}
	ptln, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ptln, err = filepath.EvalSymlinks(ptln)
	if err != nil {
		return nil, err
	}
	args, err := clusterContainerArgs(config, dir, run, l, os.Getuid(), os.Getgid(), ptln)
	if err != nil {
		return nil, err
	}
	socket, stop, err := clusterStartModelBroker(key, l.Deadline)
	if err != nil {
		return nil, err
	}
	args = clusterModelContainerArgs(args, socket)
	cmd.Path, cmd.Args, cmd.Env, cmd.Err = docker, append([]string{docker}, args...), env, nil
	return func() (bool, error) {
		stop()
		defer os.RemoveAll(config)
		return false, clusterRemoveContainer(docker, config, dir, run.ID, env, false)
	}, nil
}

// The Docker client can stop while the daemon still owns its container. The
// CID file and label are set by the supervisor outside every writable mount.
func clusterRemoveContainer(docker, config, dir, runID string, env []string, browser bool) error {
	label, cid := clusterContainerIdentity(runID, browser)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	data, err := os.ReadFile(filepath.Join(dir, cid))
	if errors.Is(err, os.ErrNotExist) {
		list := exec.CommandContext(ctx, docker, "--config", config, "ps", "-aq", "--no-trunc", "--filter", "label="+label)
		list.Env = env
		data, err = list.Output()
		if err != nil {
			return errors.New("container ownership unavailable")
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			return nil
		}
	} else if err != nil {
		return err
	}
	id := strings.TrimSpace(string(data))
	if len(id) != 64 || !clusterCommit.MatchString(id) {
		return errors.New("invalid owned container ID")
	}
	rm := exec.CommandContext(ctx, docker, "--config", config, "container", "rm", "-f", id)
	rm.Env = env
	out, err := rm.CombinedOutput()
	if err != nil && !strings.Contains(string(out), "No such container") {
		return errors.New("container removal unconfirmed")
	}
	return nil
}
