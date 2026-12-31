package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func TestClusterLinuxSandboxedBrowserImage(t *testing.T) {
	profile := os.Getenv("PTLN_TEST_CLUSTER_BROWSER_SECCOMP")
	if profile == "" {
		t.Skip("set PTLN_TEST_CLUSTER_BROWSER_SECCOMP to run the offline browser fixture")
	}
	image := os.Getenv("PTLN_TEST_CLUSTER_IMAGE")
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || os.Getuid() <= 0 || !filepath.IsAbs(profile) || !clusterImageDigest.MatchString(image) {
		t.Fatal("requires a non-root Linux/amd64 worker, an absolute seccomp profile path and a digest-pinned image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	root := t.TempDir()
	t.Setenv("HOME", root)
	profileBytes, err := os.ReadFile(profile)
	jobsTestOK(t, err)
	installed := filepath.Join(root, clusterBrowserSeccompFile)
	if clusterLinuxBrowserProbe(ctx, root, image, io.Discard) == nil {
		t.Fatal("browser probe accepted missing seccomp profile")
	}
	jobsTestWrite(t, installed, "unconfined")
	if clusterLinuxBrowserProbe(ctx, root, image, io.Discard) == nil {
		t.Fatal("browser probe accepted unapproved seccomp profile")
	}
	jobsTestOK(t, os.WriteFile(installed, profileBytes, 0600))
	probeLog, err := os.Create(filepath.Join(root, "probe.log"))
	jobsTestOK(t, err)
	err = clusterLinuxBrowserProbe(ctx, root, image, probeLog)
	jobsTestOK(t, probeLog.Close())
	if err != nil {
		data, _ := os.ReadFile(probeLog.Name())
		t.Fatalf("production browser probe: %v\n%s", err, data)
	}

	for _, tc := range []struct {
		name, receipt string
		pass          bool
	}{
		{"passed", "echo PTLN_BROWSER_VERIFIED", true},
		{"skipped", "echo 'browser was skipped'", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp(root, "verify-")
			jobsTestOK(t, err)
			work, result := filepath.Join(dir, "work"), filepath.Join(dir, "result")
			for _, path := range []string{work, result, filepath.Join(dir, "snapshot.git")} {
				jobsTestOK(t, os.Mkdir(path, 0700))
			}
			jobsTestWrite(t, filepath.Join(dir, "gitfile"), "gitdir: /run/partyline/git\n")
			jobsTestWrite(t, filepath.Join(result, "input"), "fixture")
			jobsTestWrite(t, filepath.Join(dir, "browser-check.sh"), `
test "$(id -u)" != 0
test -x "$PARTYLINE_TEST_CHROME"
test -f .git
test -r "$PTLN_JOB_RESULT_DIR/input"
test ! -e /var/run/docker.sock
test -z "${PTLN_JOB_TOKEN:-}"
if touch "$PTLN_JOB_RESULT_DIR/invalid" 2>/dev/null; then exit 1; fi
`+tc.receipt+"\n")
			run := jobs.Run{ID: filepath.Base(dir), JobID: "browser-fixture", ResultDir: result}
			l := jobsLaunch{Engine: "codex", Repo: work, Worktree: work, ClusterImage: image, BrowserSeccomp: installed, Deadline: time.Now().Add(30 * time.Second)}
			log, err := os.Create(filepath.Join(dir, "browser.log"))
			jobsTestOK(t, err)
			verifyErr, uncertain := jobsVerifyBrowser(ctx, dir, run, l, nil, log)
			jobsTestOK(t, log.Close())
			data, err := os.ReadFile(log.Name())
			jobsTestOK(t, err)
			if uncertain || (verifyErr == nil) != tc.pass || !strings.Contains(string(data), "PTLN_BROWSER_SANDBOX_VERIFIED") {
				t.Fatalf("production browser verification = %v, uncertain = %t\n%s", verifyErr, uncertain, data)
			}
			if !tc.pass && (verifyErr.Error() != "missing browser verification receipt" || !strings.Contains(string(data), "browser was skipped")) {
				t.Fatalf("expected a missing receipt after running the skipped harness, got %v\n%s", verifyErr, data)
			}
		})
	}
}
