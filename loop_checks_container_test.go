package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestValidCheckImage(t *testing.T) {
	for _, ok := range []string{"golang:1.27.3", "ghcr.io/acme/tools:2026-11", "golang@sha256:" + strings.Repeat("a", 64)} {
		if err := validCheckImage(ok); err != nil {
			t.Errorf("%s rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"golang", "golang:latest", "Golang:1", "golang:1 ; rm -rf /", "", "-v:/x"} {
		if validCheckImage(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	c := &loopConfig{Reviewers: [][]string{{"codex"}}, ChecksContainer: "golang:latest"}
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "pinned") {
		t.Fatalf("config accepted an unpinned image: %v", err)
	}
}

func TestContainerCheckArgsIsolation(t *testing.T) {
	root := t.TempDir()
	jobsTestOK(t, os.Mkdir(filepath.Join(root, ".git"), 0o700))
	args := containerCheckArgs("golang:1.27.3", "", "ptln-check-x", root, "/s", "/mod", "go test ./...")
	joined := strings.Join(args, " ")
	for _, want := range []string{"--network none", "--pull never", "--cap-drop ALL", "no-new-privileges", "--rm",
		root + ":" + root, filepath.Join(root, ".git") + ":" + filepath.Join(root, ".git") + ":ro", "/mod:/gomod:ro", "GOPROXY=off"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	home, _ := os.UserHomeDir()
	allowed := []string{"HOME", "TMPDIR", "XDG_CACHE_HOME", "GOCACHE", "GOTOOLCHAIN", "GOFLAGS", "GOMODCACHE", "GOPROXY"}
	for i, a := range args {
		if a == "-v" && strings.HasPrefix(args[i+1], home+":") {
			t.Fatalf("home directory mounted: %s", args[i+1])
		}
		if strings.Contains(a, "docker.sock") {
			t.Fatal("docker socket mounted")
		}
		if a == "-e" && !slices.Contains(allowed, strings.SplitN(args[i+1], "=", 2)[0]) {
			t.Fatalf("unexpected env passed into the container: %s", args[i+1])
		}
	}
	if args[len(args)-1] != "go test ./..." || args[len(args)-4] != "golang:1.27.3" {
		t.Fatalf("command or image misplaced: %v", args[len(args)-4:])
	}
}

// A stub docker exits 125 (could not run the container): the check must pause the loop as an
// environment problem, never count as a test failure.
func TestContainerCheckDaemonFailureIsInfra(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, stub, "#!/bin/sh\n[ \"$1\" = version ] && exit 0\necho 'Unable to find image golang:1.27.3 locally: No such image' >&2\nexit 125\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	root, _ := loopRepo(t)
	got := runContainerChecks(root, "golang:1.27.3", "", []string{"go test ./..."}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra || got.Checks[0].Exit != -1 || !strings.Contains(got.Checks[0].Tail, "docker pull golang:1.27.3") {
		t.Fatalf("%+v", got)
	}
	if checksEnvProblem(root, got) == "" {
		t.Fatal("a container that never ran did not pause the loop")
	}
}

func TestBuilderChecksUseConfiguredContainer(t *testing.T) {
	var gotImage string
	old := containerCheckRunner
	containerCheckRunner = func(root, image, network string, cmds []string, logPath string) loopCheckRound {
		gotImage = image
		return loopCheckRound{}
	}
	defer func() { containerCheckRunner = old }()
	r := &loopRun{Batch: "b1", Repo: t.TempDir(), Config: &loopConfig{ChecksContainer: "golang:1.27.3"}}
	runLoopChecksFor(r, []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if gotImage != "golang:1.27.3" {
		t.Fatalf("builder checks did not use the configured container: %q", gotImage)
	}
}

const containerProbe = `package main

import (
	"strconv"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
)

func main() {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer s.Close()
	r, err := http.Get(s.URL)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	r.Body.Close()
	if _, err := net.Dial("tcp", "1.1.1.1:443"); err == nil {
		fmt.Println("network reachable")
		os.Exit(1)
	}
	fmt.Println("loopback ok, network blocked")
}
`

// Runs only where Docker and the pinned image are present (PTLN_TEST_CHECK_IMAGE=golang:1.27.3):
// a check gets a working private loopback and cannot reach the network.
func TestContainerCheckLoopbackAndNoNetwork(t *testing.T) {
	image := os.Getenv("PTLN_TEST_CHECK_IMAGE")
	if image == "" {
		t.Skip("set PTLN_TEST_CHECK_IMAGE to a present image to run the Docker integration test")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	// The package tests run with a scratch HOME, which hides Docker's context; point the client at
	// the real daemon socket explicitly.
	if os.Getenv("DOCKER_HOST") == "" {
		if sock := os.Getenv("PTLN_TEST_DOCKER_HOST"); sock != "" {
			t.Setenv("DOCKER_HOST", sock)
		}
	}
	root, _ := loopRepo(t)
	jobsTestOK(t, os.MkdirAll(filepath.Join(root, "probe"), 0o700))
	jobsTestWrite(t, filepath.Join(root, "probe", "main.go"), containerProbe)
	got := runContainerChecks(root, image, "", []string{"cd probe && GOFLAGS=-mod=mod go run main.go"}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || got.Checks[0].Exit != 0 || !strings.Contains(got.Checks[0].Tail, "loopback ok, network blocked") {
		t.Fatalf("%+v", got)
	}
}

func TestContainerCheckDaemonDownIsInfra(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, stub, "#!/bin/sh\necho 'Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?' >&2\nexit 1\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	root, _ := loopRepo(t)
	got := runContainerChecks(root, "golang:1.27.3", "", []string{"go test ./..."}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra {
		t.Fatalf("daemon down counted as a failing check: %+v", got)
	}
}

// Like host checks, a container round reports the tree it measured, and a check that changes the
// tree makes the round stale.
func TestContainerChecksRecordTreeAndStale(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	// The stub "runs" the command on the host so a tree change is observable.
	jobsTestWrite(t, stub, "#!/bin/sh\n[ \"$1\" = version ] && exit 0\neval \"$(eval echo \\${$#})\"\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	root, _ := loopRepo(t)
	clean := runContainerChecks(root, "golang:1.27.3", "", []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if clean.Tree == "" || clean.Stale {
		t.Fatalf("unchanged tree not recorded: %+v", clean)
	}
	dirty := runContainerChecks(root, "golang:1.27.3", "", []string{"echo changed > " + filepath.Join(root, "new.txt")}, filepath.Join(t.TempDir(), "log"))
	if !dirty.Stale || dirty.Tree == clean.Tree {
		t.Fatalf("tree change not detected: %+v", dirty)
	}
}

func TestContainerCheckRootRules(t *testing.T) {
	root, _ := loopRepo(t)
	if _, err := containerCheckRoot(root); err != nil {
		t.Fatalf("ordinary repo refused: %v", err)
	}
	home, _ := os.UserHomeDir()
	for _, bad := range []string{"/", home, filepath.Dir(home)} {
		if _, err := containerCheckRoot(bad); err == nil {
			t.Errorf("%s accepted as a container check root", bad)
		}
	}
	outside := t.TempDir()
	linked := t.TempDir()
	jobsTestOK(t, os.Symlink(outside, filepath.Join(linked, ".git")))
	if _, err := containerCheckRoot(linked); err == nil || !strings.Contains(err.Error(), "not a plain directory or file") {
		t.Fatalf("symlinked .git accepted: %v", err)
	}
	stub := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, stub, "#!/bin/sh\necho ran > "+filepath.Join(outside, "ran")+"\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	got := runContainerChecks(linked, "golang:1.27.3", "", []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra {
		t.Fatalf("unsafe root did not stop before docker: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "ran")); err == nil {
		t.Fatal("docker was invoked for an unsafe root")
	}
}

// A docker client that never answers the preflight must not stall the loop: it is bounded and
// reported as an environment problem.
func TestContainerCheckHungDockerIsBoundedInfra(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the preflight bound")
	}
	stub := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, stub, "#!/bin/sh\nexec sleep 600\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_API_VERSION", "")
	root, _ := loopRepo(t)
	got := runContainerChecks(root, "golang:1.27.3", "", []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra || !strings.Contains(got.Checks[0].Tail, "did not answer") {
		t.Fatalf("%+v", got)
	}
}

func TestContainerCheckRefusesRemoteDocker(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	ran := filepath.Join(t.TempDir(), "ran")
	jobsTestWrite(t, stub, "#!/bin/sh\n[ \"$1\" = run ] && touch "+ran+"\nexit 0\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "tcp://build-box:2376")
	root, _ := loopRepo(t)
	got := runContainerChecks(root, "golang:1.27.3", "", []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra || !strings.Contains(got.Checks[0].Tail, "local Docker daemon") {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("docker run invoked against a remote daemon")
	}
}

// DOCKER_CONTEXT wins over DOCKER_HOST in the docker client, so a remote context must be refused
// even when DOCKER_HOST names a local socket, and the pinned env must carry only the checked host.
func TestContainerCheckRemoteContextOverridesLocalHost(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, stub, "#!/bin/sh\nif [ \"$1\" = context ]; then echo tcp://build-box:2376; exit 0; fi\nexit 0\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKER_CONTEXT", "remote-box")
	if _, err := dockerEnv(stub); err == nil || !strings.Contains(err.Error(), "local Docker daemon") {
		t.Fatalf("remote context accepted: %v", err)
	}
	local := filepath.Join(t.TempDir(), "docker")
	jobsTestWrite(t, local, "#!/bin/sh\nif [ \"$1\" = context ]; then echo unix:///run/docker.sock; fi\nexit 0\n")
	jobsTestOK(t, os.Chmod(local, 0o700))
	t.Setenv("DOCKER_API_VERSION", "1.41")
	env, err := dockerEnv(local)
	jobsTestOK(t, err)
	for _, kv := range env {
		if strings.HasPrefix(kv, "DOCKER_CONTEXT=") || (strings.HasPrefix(kv, "DOCKER_HOST=") && kv != "DOCKER_HOST=unix:///run/docker.sock") {
			t.Fatalf("endpoint not pinned: %s", kv)
		}
	}
}

func TestValidCheckNetworkAndConfig(t *testing.T) {
	for _, bad := range []string{"host", "bridge", "none", "", "-x", "a b"} {
		if validCheckNetwork(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	jobsTestOK(t, validCheckNetwork("acmehost-test"))
	c := &loopConfig{Reviewers: [][]string{{"codex"}}, ChecksNetwork: "acmehost-test"}
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "needs checks_container") {
		t.Fatalf("network without container accepted: %v", err)
	}
	if args := strings.Join(containerCheckArgs("golang:1.27.3", "acmehost-test", "n", t.TempDir(), "/s", "", "true"), " "); !strings.Contains(args, "--network acmehost-test") {
		t.Fatalf("network not used: %s", args)
	}
}

func TestContainerCheckRefusesNonInternalNetwork(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	ran := filepath.Join(t.TempDir(), "ran")
	jobsTestWrite(t, stub, "#!/bin/sh\n[ \"$1\" = network ] && { echo false x; exit 0; }\n[ \"$1\" = run ] && touch "+ran+"\nexit 0\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKER_API_VERSION", "1.41")
	root, _ := loopRepo(t)
	got := runContainerChecks(root, "golang:1.27.3", "open-net", []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 1 || !got.Checks[0].Infra || !strings.Contains(got.Checks[0].Tail, "not internal") {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("docker run on a non-internal network")
	}
}

func TestCheckAccessHintNamesTheFix(t *testing.T) {
	if h := checkAccessHint("dial tcp 127.0.0.1:54329: connect: operation not permitted"); !strings.Contains(h, "checks_network") {
		t.Fatalf("database refusal hint: %s", h)
	}
	if h := checkAccessHint("listen tcp 127.0.0.1:0: bind: operation not permitted"); !strings.Contains(h, "checks_container") || strings.Contains(h, "checks_network") {
		t.Fatalf("listener hint: %s", h)
	}
}

// The round runs on the inspected network's ID, so a network recreated under the same name
// between checks is never used.
func TestContainerCheckPinsInspectedNetworkID(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "docker")
	args := filepath.Join(t.TempDir(), "args")
	id := strings.Repeat("a", 64)
	jobsTestWrite(t, stub, "#!/bin/sh\n[ \"$1\" = network ] && { echo true "+id+"; exit 0; }\n[ \"$1\" = run ] && echo \"$@\" >> "+args+"\nexit 0\n")
	jobsTestOK(t, os.Chmod(stub, 0o700))
	old := dockerBinary
	dockerBinary = func() (string, error) { return stub, nil }
	defer func() { dockerBinary = old }()
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKER_API_VERSION", "1.41")
	root, _ := loopRepo(t)
	runContainerChecks(root, "golang:1.27.3", "acmehost-test", []string{"true", "true"}, filepath.Join(t.TempDir(), "log"))
	b, err := os.ReadFile(args)
	jobsTestOK(t, err)
	if strings.Count(string(b), "--network "+id) != 2 || strings.Contains(string(b), "--network acmehost-test") {
		t.Fatalf("checks did not run on the pinned network ID:\n%s", b)
	}
}

// A pinned image is honoured for a session-driven single loop too, not only for batches.
func TestSingleLoopChecksUseConfiguredContainer(t *testing.T) {
	var gotImage string
	old := containerCheckRunner
	containerCheckRunner = func(root, image, network string, cmds []string, logPath string) loopCheckRound {
		gotImage = image
		return loopCheckRound{}
	}
	defer func() { containerCheckRunner = old }()
	r := &loopRun{Repo: t.TempDir(), Config: &loopConfig{ChecksContainer: "golang:1.27.3"}}
	if builderDriven(r) {
		t.Fatal("fixture should be a session-driven single loop")
	}
	runLoopChecksFor(r, []string{"true"}, filepath.Join(t.TempDir(), "log"))
	if gotImage != "golang:1.27.3" {
		t.Fatalf("single-loop checks ignored the configured container: %q", gotImage)
	}
}

// A config with only checks settings is laid over the loop settings instead of replacing them.
func TestChecksOnlyConfigOverlaysSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "c"+strconv.Itoa(len(body))+".json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	overlay, err := readLoopConfig(write(`{"checks_container":"golang:1.27.3"}`))
	if err != nil || !overlay.isOverlay() {
		t.Fatalf("checks-only config refused: %v", err)
	}
	if _, err = readLoopConfig(write(`{"checks_container":"golang:1.27.3","disputes":"ask"}`)); err == nil {
		t.Fatal("a reviewer-less config with other settings was accepted")
	}
	if _, err = readLoopConfig(write(`{}`)); err == nil {
		t.Fatal("an empty config was accepted")
	}
	_ = saveSettings(loopSettings{Builder: []string{"codex:gpt-5"}})
	c, err := startConfig(loopFlags{review: "claude,codex", config: overlay})
	if err != nil || c == nil || len(c.Reviewers) == 0 || string(c.Builder) != `["codex:gpt-5"]` || c.ChecksContainer != "golang:1.27.3" {
		t.Fatalf("overlay did not keep the settings: %+v %v", c, err)
	}
	if overlay.ChecksContainer != "golang:1.27.3" || len(overlay.Reviewers) != 0 {
		t.Fatal("merging changed the overlay itself")
	}
}

// A check in a linked worktree can run git: the main repository's .git, which the worktree's
// .git file points into, is mounted read-only at its host path.
func TestContainerChecksMountTheWorktreeGitDir(t *testing.T) {
	repo, _ := loopRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "--detach", wt).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v %s", err, out)
	}
	common, err := gitCommonDir(wt)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(containerCheckArgs("golang:1.27.3", "", "n", wt, "/s", "", "git status"), " ")
	if !strings.Contains(args, "-v "+common+":"+common+":ro") {
		t.Errorf("the worktree's git dir %s is not mounted read-only:\n%s", common, args)
	}
	if args := strings.Join(containerCheckArgs("golang:1.27.3", "", "n", repo, "/s", "", "true"), " "); strings.Count(args, ".git:ro") != 1 {
		t.Errorf("an ordinary checkout mounts more than its own .git:\n%s", args)
	}
}

// Temporary files live on the container's own disk, not the scratch bind mount, where a file
// renamed over while being read is briefly missing on Docker Desktop for Mac.
func TestContainerChecksKeepTempFilesOffTheBindMount(t *testing.T) {
	args := strings.Join(containerCheckArgs("golang:1.27.3", "", "n", t.TempDir(), "/s", "", "true"), " ")
	if !strings.Contains(args, "-e TMPDIR=/tmp ") || strings.Contains(args, "TMPDIR=/scratch") {
		t.Errorf("TMPDIR should be the container's /tmp:\n%s", args)
	}
}

// A checks container gets half the Docker engine's CPUs, so one loop cannot take over the
// machine; an engine that cannot say its count gets no cap rather than a run that fails.
func TestContainerChecksCapTheCPUs(t *testing.T) {
	for in, want := range map[string]int{"10": 5, "8": 4, "3": 1, "1": 1, "": 0, "x": 0, "0": 0} {
		if got := cpuHalf(in); got != want {
			t.Errorf("cpuHalf(%q) = %d, want %d", in, got, want)
		}
	}
	old := checkCPULimit
	t.Cleanup(func() { checkCPULimit = old })
	root := t.TempDir()
	checkCPULimit = func() int { return 5 }
	if joined := strings.Join(containerCheckArgs("img", "", "n", root, "/s", "", "true"), " "); !strings.Contains(joined, "--cpus 5") {
		t.Errorf("no CPU cap: %s", joined)
	}
	checkCPULimit = func() int { return 0 }
	if joined := strings.Join(containerCheckArgs("img", "", "n", root, "/s", "", "true"), " "); strings.Contains(joined, "--cpus") {
		t.Errorf("a cap without a CPU count: %s", joined)
	}
}
