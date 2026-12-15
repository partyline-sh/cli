package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// This fixture must run through the same sandbox or image as the submitted work.
// Use a dedicated browser binary supplied by the host or image. Never try the
// user's installed desktop application or disable Chromium's sandbox.
const browserFixture = `set -eu
b="${PARTYLINE_TEST_CHROME:-${CHROME:-}}"
case "$b" in *"/Google Chrome.app/"*|*"/Google Chrome") echo "PTLN_BROWSER_UNAVAILABLE: use a dedicated test runtime" >&2; exit 127;; /*) ;; *) echo 'PTLN_BROWSER_UNAVAILABLE: configure an absolute test browser path' >&2; exit 127;; esac
test -x "$b" || exit 127
profile=$(mktemp -d)
trap 'rm -rf "$profile"' EXIT
"$b" --headless --disable-gpu --disable-background-networking --disable-extensions --disable-sync --no-first-run --user-data-dir="$profile/data" --window-size=480,320 --screenshot="$profile/probe.png" --dump-dom 'data:text/html,<button onclick="this.textContent=42">Test</button><script>document.querySelector("button").click()</script>' >"$profile/page"
test -s "$profile/probe.png"
grep -q '>42</button>' "$profile/page"
echo PTLN_BROWSER_READY`

func browserRequired(brief string) bool {
	for _, line := range strings.Split(mdSections(brief)["verification"], "\n") {
		if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")), "browser: required") {
			return true
		}
	}
	return false
}
func browserPreflight(r *loopRun) string {
	if !browserRequired(latestBrief(r)) {
		return ""
	}
	result := runLoopChecksFor(r, []string{browserFixture}, loopFile(r.ID, "browser-probe.log"))
	if result.Stale || result.Tree == "" || len(result.Checks) != 1 || result.Checks[0].Exit != 0 || !strings.Contains(result.Checks[0].Tail, "PTLN_BROWSER_READY") {
		return "browser unavailable in this check environment. Verify the test binary, sandbox and browser-probe.log before resuming"
	}
	return ""
}
func browserEvidence(brief string, checks []loopCheck) string {
	if !browserRequired(brief) {
		return ""
	}
	found := false
	for _, a := range briefAcceptance(brief) {
		if a.Kind != "run" {
			continue
		}
		for _, c := range checks {
			if strings.TrimSpace(c.Cmd) != strings.TrimSpace(a.Value) {
				continue
			}
			if c.Exit != 0 {
				return ""
			} // application assertion failures follow normal repair handling
			for _, line := range strings.Split(c.Tail, "\n") {
				if strings.TrimSpace(line) == "PTLN_BROWSER_VERIFIED" {
					found = true
				}
			}
		}
	}
	if !found {
		return "no browser verification receipt. Check for skipped tests and verify the harness before resuming"
	}
	return ""
}

type browserHealth struct {
	State   string `json:"state"`
	Detail  string `json:"detail"`
	Checked string `json:"checked_at"`
}
type storageHealth struct {
	Last    string `json:"last_sweep"`
	Free    int64  `json:"free_bytes"`
	Removed int    `json:"removed"`
	Kept    int    `json:"kept"`
	Failed  int    `json:"failed"`
}

func scratchHealthPath() string { return filepath.Join(stateDir(), "scratch-health.json") }
func sweepReportPath() string   { return filepath.Join(stateDir(), "sweep-health.json") }

func browserProbe(ctx context.Context) browserHealth {
	report := browserHealth{State: "unavailable", Detail: "Set PARTYLINE_TEST_CHROME to a dedicated headless Chromium binary.", Checked: controlTime(time.Now())}
	browser := strings.TrimSpace(os.Getenv("PARTYLINE_TEST_CHROME"))
	if !filepath.IsAbs(browser) {
		return report
	}
	dir, err := os.MkdirTemp("", "ptln-capability-*")
	if err != nil {
		return report
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", browserFixture)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "PARTYLINE_TEST_CHROME=" + browser}
	groupSpawn(cmd)
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "PTLN_BROWSER_READY") {
		report.Detail = "Browser startup, interaction or screenshot failed in the web service environment."
		return report
	}
	report.State = "ready"
	report.Detail = "The local service rendered the fixture and captured a screenshot. Each loop checks its own runtime."
	return report
}
func healthRoutes(p *localPage) {
	var mu sync.Mutex
	current := browserHealth{State: "untested", Detail: "Run the local browser check."}
	_ = readJobsJSON(filepath.Join(stateDir(), "browser-health.json"), &current)
	health := func(w http.ResponseWriter, r *http.Request) {
		if !mu.TryLock() {
			http.Error(w, "Browser probe in progress", 409)
			return
		}
		defer mu.Unlock()
		if r.Method == "POST" {
			current = browserProbe(r.Context())
			_ = writeJobsJSON(filepath.Join(stateDir(), "browser-health.json"), current)
		}
		var d, scratch storageHealth
		_ = readJobsJSON(scratchHealthPath(), &scratch)
		_ = readJobsJSON(sweepReportPath(), &d)
		if gb, err := freeGB(stateDir()); err == nil {
			d.Free = int64(gb * 1e9)
		}
		controlJSON(w, map[string]any{"browser": current, "disk": d, "scratch": scratch})
	}
	p.read("/api/health", health)
	p.change("/api/health/probe", health)
}
