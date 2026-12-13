package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

func TestJobsBrowserNativeSandbox(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	p := jobsIsolationPaths(t)
	browser := filepath.Join(t.TempDir(), "fixture-chrome")
	jobsTestWrite(t, browser, `#!/bin/sh
set -eu
for arg do
  case "$arg" in --screenshot=*) printf fixture > "${arg#*=}";; esac
done
echo BROWSER_FIXTURE_RAN >&2
printf '<button>42</button>\n'
`)
	jobsTestOK(t, os.Chmod(browser, 0700))
	bin := t.TempDir()
	codex := filepath.Join(bin, "codex")
	jobsTestWrite(t, codex, "#!/bin/sh\nexit 99\n")
	jobsTestOK(t, os.Chmod(codex, 0700))
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	profile, err := jobsSandboxProfile(p[0], p[1], p[2], p[3], p[4], p[5], codex, p[7], jobsSandboxOptions{Browser: browser})
	jobsTestOK(t, err)
	outer := []string{"/usr/bin/sandbox-exec", "-p", profile}
	nested := exec.CommandContext(t.Context(), outer[0], append(outer[1:], "/usr/bin/sandbox-exec", "-p", `(version 1)(allow default)(deny file-write*)`, "/usr/bin/true")...)
	out, err := nested.CombinedOutput()
	canNest := err == nil
	if !canNest && !strings.Contains(string(out), "sandbox_apply: Operation not permitted") {
		t.Fatalf("nested sandbox probe: %v: %s", err, out)
	}
	if !jobsHostBrowserProbe(t.Context(), t.TempDir(), p[0], browser, false) {
		t.Fatal("unsandboxed fixture probe failed")
	}
	if ready := jobsHostBrowserProbe(t.Context(), t.TempDir(), p[0], browser, true); ready != canNest {
		t.Fatalf("browser readiness = %t, nested sandbox available = %t", ready, canNest)
	}

	dir := filepath.Dir(p[3])
	jobsTestWrite(t, filepath.Join(dir, "browser-check.sh"), "echo PTLN_BROWSER_VERIFIED\n")
	engine := &exec.Cmd{Path: outer[0], Args: outer, Env: []string{"PATH=/usr/bin:/bin"}}
	run := jobs.Run{JobID: "browser-fixture", ResultDir: p[2]}
	launch := jobsLaunch{Engine: "codex", Repo: p[1], Worktree: p[1], Browser: browser}
	var log bytes.Buffer
	err, uncertain := jobsVerifyBrowser(t.Context(), dir, run, launch, engine, &log)
	if uncertain || (err == nil) != canNest || strings.Contains(log.String(), "BROWSER_FIXTURE_RAN") != canNest ||
		strings.Contains(log.String(), "PTLN_BROWSER_VERIFIED") != canNest {
		t.Fatalf("browser verification = %v, uncertain = %t, nested sandbox available = %t\n%s", err, uncertain, canNest, &log)
	}
	if !canNest && !strings.Contains(log.String(), "cannot apply Chromium child process sandboxes") {
		t.Fatalf("missing nested sandbox diagnostic: %s", &log)
	}
	if installed := jobsHostBrowser(); !canNest && filepath.Base(installed) == "chrome-headless-shell" {
		t.Run("installed Playwright", func(t *testing.T) {
			if !jobsHostBrowserProbe(t.Context(), t.TempDir(), p[0], installed, false) {
				t.Fatal("installed browser did not render the fixture outside the job sandbox")
			}
			if jobsHostBrowserProbe(t.Context(), t.TempDir(), p[0], installed, true) {
				t.Fatal("installed browser advertised readiness despite macOS rejecting its child sandbox")
			}
		})
	}
}
