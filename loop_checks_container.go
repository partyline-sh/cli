package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// A loop can run its builder's checks in a Linux container instead of the host sandbox:
// `"checks_container": "golang:1.27.3"` in its config. The container has no network, so it gets
// its own loopback and /dev, the same isolation Linux checks get from bubblewrap. That lets test
// suites that start local servers or open a pty run identically on macOS and Linux.
//
// The container sees the repository, a scratch directory and (read-only) the host's Go module
// cache, nothing else: no home directory, credentials, Docker socket or host environment. The
// image must already be present: checks never pull, so downloads stay out of the check run.

// A pinned image: a name with an explicit tag other than latest, or a digest.
var checkImageName = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,200}(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127}|@sha256:[a-f0-9]{64})$`)

func validCheckImage(image string) error {
	if !checkImageName.MatchString(image) || strings.HasSuffix(image, ":latest") {
		return fmt.Errorf("checks_container must be a pinned image such as golang:1.27.3 or name@sha256:…, not latest or untagged")
	}
	return nil
}

// dockerBinary is a variable so tests can point it at a stub.
var dockerBinary = func() (string, error) { return exec.LookPath("docker") }

// containerCheckArgs builds the docker run arguments for one check.
func containerCheckArgs(image, network, name, root, scratch, gomodcache, cmd string) []string {
	if network == "" {
		network = "none"
	}
	args := []string{"run", "--rm", "--name", name, "--pull", "never",
		"--network", network, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", "4096", "--init",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		// The repository at its host path, so paths in output match the host; .git read-only so
		// a check cannot install hooks or rewrite history.
		"-v", root + ":" + root,
	}
	if fi, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		args = append(args, "-v", filepath.Join(root, ".git")+":"+filepath.Join(root, ".git")+":ro")
		// In a linked worktree .git is a file naming a folder under the main repository's .git,
		// which is outside root: without it every git command in a check fails with "not a git
		// repository". Mount the common .git too, read-only, at its host path.
		if !fi.IsDir() {
			if common, err := gitCommonDir(root); err == nil && common != "" && !strings.HasPrefix(common, root+string(filepath.Separator)) {
				args = append(args, "-v", common+":"+common+":ro")
			}
		}
	}
	args = append(args, "-v", scratch+":/scratch",
		"-e", "HOME=/scratch/home", "-e", "TMPDIR=/scratch/tmp", "-e", "XDG_CACHE_HOME=/scratch/cache",
		"-e", "GOCACHE=/scratch/go-cache", "-e", "GOTOOLCHAIN=local", "-e", "GOFLAGS=-buildvcs=false",
		// Never download during a check; a missing module fails with a clear message instead.
		"-e", "GOPROXY=off",
	)
	if gomodcache != "" {
		args = append(args, "-v", gomodcache+":/gomod:ro", "-e", "GOMODCACHE=/gomod")
	}
	return append(args, "-w", root, image, "/bin/sh", "-c", cmd)
}

// containerCheckRoot applies the host sandbox's rules to the directory that will be bind-mounted:
// a resolved project directory, not the home directory, its parent or Partyline state, and no
// symlinked .git that could pull another host directory into the container.
func containerCheckRoot(root string) (string, error) {
	resolved, err := resolvedCheckPath(root)
	if err != nil {
		return "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if home, err = resolvedCheckPath(home); err != nil {
		return "", err
	}
	if resolved == "/" || insideCheckPath(home, resolved) || insideCheckPath(resolved, filepath.Join(home, ".partyline")) {
		return "", fmt.Errorf("container checks require a project directory outside Partyline state, not a home directory or its parent")
	}
	if strings.ContainsAny(resolved, ":,") {
		return "", fmt.Errorf("container checks cannot mount a path containing ':' or ','")
	}
	info, err := os.Lstat(filepath.Join(resolved, ".git"))
	switch {
	case err != nil && !os.IsNotExist(err):
		return "", fmt.Errorf("container checks cannot inspect .git: %w", err)
	case err == nil && !info.Mode().IsRegular() && !info.IsDir():
		return "", fmt.Errorf("container checks refuse a .git that is not a plain directory or file")
	}
	return resolved, nil
}

// Preflight lookups run before a check's own timer starts, so each has its own bound.
const containerPreflightTimeout = 20 * time.Second

func hostGoModCache() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), containerPreflightTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", "GOMODCACHE").Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("go env GOMODCACHE did not answer within %s", containerPreflightTimeout)
	}
	if err != nil {
		return "", nil // no Go toolchain on the host: run without a module cache
	}
	dir := strings.TrimSpace(string(out))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", nil
	}
	return dir, nil
}

// dockerEnv is the docker client's own environment (it needs DOCKER_HOST, contexts and its
// config), never passed into the container. An engine older than the client is answered with
// the highest API version it supports.
func dockerEnv(docker string) ([]string, error) {
	env := os.Environ()
	ctx, cancel := context.WithTimeout(context.Background(), containerPreflightTimeout)
	defer cancel()
	// Only a local daemon: a remote one would bind-mount its own filesystem at the repo path, so
	// the checks would run on a different checkout from the one measured and validated here.
	// DOCKER_CONTEXT overrides DOCKER_HOST, so resolve the effective endpoint, then pin it: every
	// later docker call uses exactly the validated socket.
	host := os.Getenv("DOCKER_HOST")
	if name := os.Getenv("DOCKER_CONTEXT"); name != "" || host == "" {
		args := []string{"context", "inspect", "--format", "{{.Endpoints.docker.Host}}"}
		if name != "" {
			args = append(args, name)
		}
		out, err := exec.CommandContext(ctx, docker, args...).Output()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("docker did not answer within %s; is Docker running?", containerPreflightTimeout)
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read the Docker context: %v", err)
		}
		host = strings.TrimSpace(string(out))
	}
	if !strings.HasPrefix(host, "unix://") {
		return nil, fmt.Errorf("container checks need a local Docker daemon (unix socket), not %q", host)
	}
	env = append(withoutEnv(env, "DOCKER_CONTEXT", "DOCKER_HOST"), "DOCKER_HOST="+host)
	if os.Getenv("DOCKER_API_VERSION") != "" {
		return env, nil
	}
	probe := exec.CommandContext(ctx, docker, "version", "--format", "{{.Server.APIVersion}}")
	probe.Env = env
	out, _ := probe.CombinedOutput()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("docker did not answer within %s; is Docker running?", containerPreflightTimeout)
	}
	if m := regexp.MustCompile(`Maximum supported API version is ([0-9.]+)`).FindSubmatch(out); m != nil {
		env = append(env, "DOCKER_API_VERSION="+string(m[1]))
	}
	return env, nil
}

func runContainerChecks(root, image, network string, cmds []string, logPath string) (out loopCheckRound) {
	// As for host checks: record the tree the checks ran on, and mark the round stale if a check
	// changed it, so the loop never reviews or accepts a tree its checks did not measure.
	before, _ := workTreeID(root)
	defer func() {
		after, _ := workTreeID(root)
		out.Tree, out.Stale = after, before == "" || before != after
	}()
	log, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if log != nil {
		defer log.Close()
	}
	infra := func(cmd, why string) loopCheck {
		res := loopCheck{Cmd: cmd, Exit: -1, Infra: true, Tail: "container check could not start: " + why}
		if log != nil {
			fmt.Fprintf(log, "\n$ %s\n%s\n", cmd, res.Tail)
		}
		return res
	}
	docker, err := dockerBinary()
	if err == nil {
		err = validCheckImage(image)
	}
	if err == nil {
		root, err = containerCheckRoot(root)
	}
	scratch, release := "", func() {}
	if err == nil {
		scratch, release, err = newScratch("ptln-ccheck-*", "")
	}
	if err != nil {
		for _, c := range cmds {
			out.Checks = append(out.Checks, infra(c, err.Error()))
		}
		return out
	}
	defer release()
	for _, d := range []string{"home", "tmp", "cache", "go-cache"} {
		_ = os.MkdirAll(filepath.Join(scratch, d), 0o700)
	}
	env, err := dockerEnv(docker)
	if err == nil && network != "" {
		// Run every check on the network ID that was inspected, not the name: a network recreated
		// under the same name between checks is a different, unverified network.
		network, err = checkInternalNetwork(docker, env, network)
	}
	modcache := ""
	if err == nil {
		modcache, err = hostGoModCache()
	}
	if err != nil {
		for _, c := range cmds {
			out.Checks = append(out.Checks, infra(c, err.Error()))
		}
		return out
	}
	for _, c := range cmds {
		// A previous check can rewrite the tree (for example replace .git with a symlink), so the
		// mount rules are checked again before every command.
		if _, err := containerCheckRoot(root); err != nil {
			out.Checks = append(out.Checks, infra(c, err.Error()))
			continue
		}
		out.Checks = append(out.Checks, runContainerCheck(docker, env, image, network, root, scratch, modcache, c, log))
	}
	return out
}

func runContainerCheck(docker string, env []string, image, network, root, scratch, modcache, cmd string, log *os.File) loopCheck {
	var id [6]byte
	_, _ = rand.Read(id[:])
	name := "ptln-check-" + hex.EncodeToString(id[:])
	ctx, cancel := context.WithTimeout(context.Background(), loopCheckTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, docker, containerCheckArgs(image, network, name, root, scratch, modcache, cmd)...)
	c.Dir, c.Env = root, env
	groupSpawn(c)
	start := time.Now()
	output, err := c.CombinedOutput()
	if ctx.Err() != nil {
		// Killing the client does not stop the container; remove it explicitly, with the same
		// client environment and a bound of its own.
		rmCtx, rmCancel := context.WithTimeout(context.Background(), 30*time.Second)
		rm := exec.CommandContext(rmCtx, docker, "rm", "-f", name)
		rm.Env = env
		_ = rm.Run()
		rmCancel()
	}
	res := loopCheck{Cmd: cmd, Seconds: int(time.Since(start).Seconds()), Tail: tailText(string(output), 30), Failures: checkFailureNames(string(output))}
	switch {
	case ctx.Err() != nil:
		res.Exit, res.Tail = -1, fmt.Sprintf("timed out after %s\n%s", loopCheckTimeout, res.Tail)
	case err == nil:
		res.Exit = 0
	default:
		res.Exit = -1
		if ee, ok := err.(*exec.ExitError); ok {
			res.Exit = ee.ExitCode()
		}
		// docker exits 125 when it cannot run the container at all (daemon down, image missing):
		// the checks never ran, which must pause the loop rather than count as a failure.
		if res.Exit == 125 || strings.Contains(string(output), "Cannot connect to the Docker daemon") {
			res.Exit, res.Infra = -1, true
			hint := ""
			if strings.Contains(string(output), "No such image") || strings.Contains(string(output), "pull access") {
				hint = fmt.Sprintf("image %s is not present; run `docker pull %s` first\n", image, image)
			}
			res.Tail = "container check could not start: " + hint + res.Tail
		}
	}
	if log != nil {
		fmt.Fprintf(log, "\n$ %s   (container %s, exit %d, %ds)\n%s", cmd, image, res.Exit, res.Seconds, output)
	}
	return res
}

// A loop may name a Docker network for its checks (`checks_network`), so tests can reach services
// such as a test database. Partyline does not create it or attach anything: the person makes it
// with `docker network create --internal <name>` and connects only the services the tests need.
// It must be internal, so a check still has no route to the internet or the host.
var checkNetworkName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func validCheckNetwork(name string) error {
	if !checkNetworkName.MatchString(name) || name == "host" || name == "bridge" || name == "none" {
		return fmt.Errorf("checks_network must name a user-created internal Docker network (not host, bridge or none)")
	}
	return nil
}

func checkInternalNetwork(docker string, env []string, name string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), containerPreflightTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, docker, "network", "inspect", "--format", "{{.Internal}} {{.ID}}", name)
	c.Env = env
	out, err := c.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("docker did not answer within %s; is Docker running?", containerPreflightTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("Docker network %q does not exist; create it with `docker network create --internal %s` and connect the services the tests need", name, name)
	}
	internal, id, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if internal != "true" {
		return "", fmt.Errorf("Docker network %q is not internal, so checks on it could reach the internet; recreate it with `docker network create --internal %s`", name, name)
	}
	if !regexp.MustCompile(`^[a-f0-9]{12,64}$`).MatchString(id) {
		return "", fmt.Errorf("Docker network %q has no readable ID", name)
	}
	return id, nil
}
