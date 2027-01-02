package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	eng "partyline.sh/partyline/internal/engine"
)

// The test binary never touches the person's live tmux server from a run's state change; the
// indicator tests put the real function back against a scratch server.
func init() {
	// No test's build writes enough to need the disk check, and the real disk is the host's: with
	// less than loopMinFreeGB free (a Docker VM, a nearly full laptop) TestBuilderFailover sat in
	// waitForDisk until the run timed out. TestWaitForDisk sets its own.
	freeGB = func(string) (float64, error) { return 1000, nil }
	if os.Getenv("PARTYLINE_PANEL_TEST_HELPER") == "1" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "mcp", "_ask-popup", "_panel-engine":
			main()
			os.Exit(0)
		}
	}
	// Inside a job run, the agent's `ptln` on PATH links to the supervisor executable, which in tests
	// is this binary: `ptln jobs done …` must reach the real command, not the catch-all exit below.
	if len(os.Args) > 2 && os.Args[1] == "jobs" && os.Args[2] == "done" {
		c := jobsCLI{out: os.Stdout, getenv: os.Getenv}
		if err := c.run(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "_jobs-supervise" {
		if err := jobsSuperviseMain(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	// The test binary is also a contractor's runner in TestContractorsTmux: the window it opens
	// runs `<this binary> _contractor <id>` with the scratch server's HOME, before anything below
	// would move HOME. Only with the launching home named: a test's runner never looks for the
	// real one.
	if len(os.Args) > 2 && os.Args[1] == "_contractor" {
		if len(os.Args) > 3 {
			contractorEntry(os.Args[2:])
		} else {
			contractorMain(os.Args[2])
		}
		os.Exit(0)
	}
	// TestLoopBuilderTmux's builder and rounds: the contractor window runs `loop _build`, which runs
	// the round as `loop _round`, each in its own process with nothing stubbed.
	if len(os.Args) > 2 && os.Args[1] == "loop" && (os.Args[2] == "_build" || os.Args[2] == "_round" || os.Args[2] == "_review") {
		loopMain(os.Args[2:])
		os.Exit(0)
	}
	if os.Getenv("PARTYLINE_CLUSTER_LOOP_FIXTURE") == "1" && len(os.Args) > 2 {
		if os.Args[1] == "cluster" && os.Args[2] == "loop" {
			clusterMain(os.Args[2:])
			os.Exit(0)
		}
		if os.Args[1] == "loop" && os.Args[2] == "_batchreview" {
			loopMain(os.Args[2:])
			os.Exit(0)
		}
	}
	// The contractor row's #() job: it only reads records and prints, so the e2e test can check
	// what tmux draws.
	if len(os.Args) == 3 && os.Args[1] == "tmux" && os.Args[2] == "--contractors-row" {
		fmt.Print(contractorRow(loadContractors(), contractorParentName, time.Now()))
		os.Exit(0)
	}
	// A scratch server's tmux.conf names this binary in its hooks and status rows (`tmux
	// --save-workspace`, `tmux --status …`). Run that way it would run the whole suite, whose tmux
	// tests kill the very server that ran it; it does nothing instead.
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		os.Exit(0)
	}
	// Every tmux call a test makes goes to a scratch server unless the test names its own socket
	// (t.Setenv overrides this). Without it a test that reaches tmuxCmd talked to the person's real
	// server: TestLauncherActions once sourced its temp-dir tmux.conf there, rebinding ctrl-\ to
	// the test binary, which is deleted when the run ends.
	if os.Getenv("PARTYLINE_TMUX_SOCKET") == "" {
		os.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-test-default")
	}
	// The same for state: a test that does not set HOME wrote into the person's ~/.partyline (a
	// batch from TestBatchApprovalRefusesARemovedConfig sat in their Loops tab for a day). Every
	// test starts in a scratch home; t.Setenv("HOME", …) still overrides it. Git still finds who
	// commits through the person's global config, which is read-only here.
	if real, err := os.UserHomeDir(); err == nil {
		// Go's caches follow HOME. Left alone, every run that built anything downloaded the
		// modules again and compiled into a fresh cache inside the scratch home: about 790 MB
		// a run. They stay where the person's own builds keep them.
		if os.Getenv("GOCACHE") == "" {
			if cache, err := os.UserCacheDir(); err == nil {
				os.Setenv("GOCACHE", filepath.Join(cache, "go-build"))
			}
		}
		if os.Getenv("GOMODCACHE") == "" {
			gopath := filepath.Join(real, "go")
			if first := filepath.SplitList(os.Getenv("GOPATH")); len(first) > 0 && first[0] != "" {
				gopath = first[0]
			}
			os.Setenv("GOMODCACHE", filepath.Join(gopath, "pkg", "mod"))
		}
		// A helper process started from this binary by a test already has a scratch home: the
		// one its parent made, or the one the test chose. Making another here left a folder
		// behind for every helper that ends through os.Exit, which skips TestMain's cleanup.
		if os.Getenv(testHomeOwnerEnv) == "" {
			scratch := testHome()
			if gc := filepath.Join(real, ".gitconfig"); fileExists(gc) {
				os.Setenv("GIT_CONFIG_GLOBAL", gc)
			}
			os.Setenv("HOME", scratch)
			os.Setenv(testHomeOwnerEnv, fmt.Sprint(os.Getpid()))
			testScratchHome = scratch
		}
	}
	// The test binary never touches the person's menu bar: `ptln llms` (TestTmuxRequiredExit runs it)
	// wakes the tray, which SIGTERMs every running ptln-tray and starts one from the scratch HOME.
	wakeTray, tmuxBareWake = func() {}, func() {}
	markWaiting = func(*loopRun) {}
	spawnDecide = func(string) {} // the decider's own tests call loopDecide
	spawnBatchReview = func(string) error { return nil }
	spawnWatcher = func() error { return nil }
	// Nor does it open a browser, or serve the web page on the port a real watcher uses.
	usageOpen = func(string) {}
	boardPageOpen, screenWebOpen = func() error { return nil }, func() error { return nil }
	webPortDefault = webTestFreePort(4)
	// No test asks the installed opencode for its version; a test about opencode 2 sets it.
	eng.OpencodeMajor = func() int { return 1 }
	// Nor does any test read the person's own opencode configuration: HOME is a scratch folder,
	// and the global folder is found under it.
	os.Unsetenv("XDG_CONFIG_HOME")
	realTmuxServerUp = tmuxServerUp
	tmuxServerUp = func() bool { return false } // the test binary never starts a watcher
	spawnScopeReview = scopeReviewRun           // in-process, so a test sees the outcome at once
	realBatchScopeCheck = batchScopeCheck
	batchScopeCheck = func(*loopRun, string, string) string { return "" }
	decisionProvenance = func() map[string]any { return map[string]any{"test": true} }
	spawnRound = func(id string, n int) error {
		spawnedRounds = append(spawnedRounds, fmt.Sprintf("%s/%d", id, n))
		return nil
	}
	// Batch steps are builder-driven: by default a test records the builder it would start and
	// commits nothing; TestLoopBuilder puts the real ones back.
	realBuilderCheckRunner = builderCheckRunner
	// These tests cover loop decisions, not OS namespaces. Native sandbox tests
	// below the runner boundary verify confinement and fail-closed behavior separately.
	builderCheckRunner = runLoopChecksEnv
	realStartLoopBuilder, realBuilderAdvance = startLoopBuilder, builderAdvance
	startLoopBuilder = func(r *loopRun, task string, reportOnly bool) error {
		startedBuilders = append(startedBuilders, task)
		r.Builder, r.Builds, r.BuilderEngine, r.ReportOnly = fmt.Sprintf("b%05d", r.Builds+1), r.Builds+1, "claude", reportOnly
		r.BuildRevision, r.BuilderStopped = r.Revision, false
		return nil
	}
	builderAdvance = func(string) {}
	spawnArbitrate = func(id string) error { arbitratePending(id); return nil } // in-process
	// Reviews run in-process unless a test puts the contractor back (TestReviewerContractor).
	realRunReviewerContractor = runReviewerContractor
	runReviewerContractor = func(ctx context.Context, _ reviewAt, e loopEngine, dir, prompt string) (string, loopTokens, error) {
		return runReviewer(ctx, e, dir, prompt)
	}
}

// startedBuilders records the tasks of the builders a test started.
var startedBuilders []string

var realStartLoopBuilder func(*loopRun, string, bool) error
var realRunReviewerContractor func(context.Context, reviewAt, loopEngine, string, string) (string, loopTokens, error)
var realBuilderAdvance func(string)

var realBuilderCheckRunner func(string, []string, string, []string) loopCheckRound

// spawnedRounds records the rounds a test started.
var spawnedRounds []string

// realBatchScopeCheck is the scope review before the stub, for the test that drives it with stubbed
// reviewers.
var realBatchScopeCheck func(*loopRun, string, string) string

// realTmuxServerUp is the server check before the stub, for the watcher's own-process test.
var realTmuxServerUp func() bool

// No test reaches the person's tmux server: the package default socket is a scratch one.
func TestTestsNeverUseTheLiveTmuxSocket(t *testing.T) {
	if got := tmuxSocketName(); got == "partyline" {
		t.Fatalf("tests run against the live socket %q", got)
	}
}

// No test writes into the person's home: the package default HOME is a scratch directory.
func TestTestsNeverUseTheRealHome(t *testing.T) {
	if h, _ := os.UserHomeDir(); !strings.Contains(h, "ptln-test-home-") && !strings.HasPrefix(h, os.TempDir()) && !strings.Contains(h, "/T/") {
		t.Fatalf("tests run with HOME %q", h)
	}
}

// testHomes holds every test run's scratch home, named by its process, so one left by a process
// that was killed is cleared by the next run. Only this package makes the folder or writes in it.
func testHomes() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("ptln-test-home-%d", os.Getuid()))
}

func testHome() string {
	_ = os.Mkdir(testHomes(), 0o700)
	if _, _, err := dirIdentity(testHomes()); err != nil {
		panic(err) // a link or someone else's folder: never delete inside it
	}
	clearTestHomes()
	ownTestHome := filepath.Join(testHomes(), strconv.Itoa(os.Getpid()))
	_ = removeTree(ownTestHome) // an earlier process with this number
	if err := os.Mkdir(ownTestHome, 0o700); err != nil {
		panic(err)
	}
	return ownTestHome
}

// clearTestHomes deletes the homes of processes that have ended.
func clearTestHomes() {
	entries, _ := os.ReadDir(testHomes())
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 && !pidAlive(pid) {
			removeScratchHome(filepath.Join(testHomes(), e.Name()))
		}
	}
}
