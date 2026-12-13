package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Keep this opt-in proof independent of worker eligibility and model credentials.
func TestClusterLinuxSandboxedBrowserImage(t *testing.T) {
	profile := os.Getenv("PTLN_TEST_CLUSTER_BROWSER_SECCOMP")
	if profile == "" {
		t.Skip("set PTLN_TEST_CLUSTER_BROWSER_SECCOMP to run the offline browser fixture")
	}
	image := os.Getenv("PTLN_TEST_CLUSTER_IMAGE")
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || os.Getuid() <= 0 || !filepath.IsAbs(profile) || !clusterImageDigest.MatchString(image) {
		t.Fatal("requires a non-root Linux/amd64 worker, an absolute seccomp profile path and a digest-pinned image")
	}
	docker, err := dockerBinary()
	jobsTestOK(t, err)
	env, err := clusterDockerEnv(docker)
	jobsTestOK(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	args := append(clusterContainerBase(t.TempDir(), os.Getuid(), os.Getgid()),
		"--network=none", "--security-opt=seccomp="+profile, "--env", "HOME=/tmp",
		"--entrypoint=/usr/bin/timeout", image, "--kill-after=2s", "30", "/bin/sh", "-c",
		browserFixture+"\n"+`
"$PARTYLINE_TEST_CHROME" --headless --allow-chrome-scheme-url --disable-gpu --disable-background-networking --no-first-run --user-data-dir="$profile/diagnostics" --dump-dom chrome://sandbox/ > "$profile/sandbox.html"
for feature in 'PID namespaces' 'Network namespaces' 'Seccomp-BPF sandbox'; do
    grep -Fq ">$feature</td><td class=\"good\">Yes</td>" "$profile/sandbox.html" || exit 1
done
grep -Fq '>Layer 1 Sandbox</td><td class="good">Namespace</td>' "$profile/sandbox.html"
echo PTLN_BROWSER_SANDBOX_VERIFIED`)
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = env
	var log bytes.Buffer
	if err := jobsBrowserReceipt(cmd, "PTLN_BROWSER_SANDBOX_VERIFIED", &log); err != nil {
		t.Fatalf("browser fixture: %v\n%s", err, log.String())
	}
}
