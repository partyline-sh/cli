package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Checks run in the repository itself, not in a copy: a copy has no node_modules, virtualenv or
// build cache, so most projects' tests cannot run there. They run through the person's login
// shell, and through direnv when the repository has an .envrc, so they see the tools and versions
// the person does. The tree is measured before and after; a check run during which the work
// changed is marked stale rather than trusted.

const loopCheckTimeout = 10 * time.Minute

type loopCheck struct {
	Cmd      string   `json:"cmd"`
	Exit     int      `json:"exit"` // -1: did not finish (timeout or could not start)
	Seconds  int      `json:"seconds"`
	Tail     string   `json:"tail,omitempty"`     // last lines of output, for the session
	Infra    bool     `json:"infra,omitempty"`    // sandbox could not run the check meaningfully
	Failures []string `json:"failures,omitempty"` // recognized failing test names from full output
}

type loopCheckRound struct {
	Checks []loopCheck `json:"checks"`
	Tree   string      `json:"tree"`  // working tree the checks ran against
	Stale  bool        `json:"stale"` // the tree changed while they ran
}

// loopCheckCommand is the argv that runs cmd in root the way the person's own terminal would.
func loopCheckCommand(root, cmd string) []string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	argv := []string{shell, "-lc", cmd}
	if _, err := os.Stat(filepath.Join(root, ".envrc")); err == nil {
		if direnv, err := exec.LookPath("direnv"); err == nil {
			argv = append([]string{direnv, "exec", root}, argv...)
		}
	}
	return argv
}

// runLoopChecks runs every command in root, appending full output to logPath, with the person's
// environment (checksEnv).
func runLoopChecks(root string, cmds []string, logPath string) loopCheckRound {
	return runLoopChecksEnv(root, cmds, logPath, checksEnv(false))
}

// runLoopChecksFor isolates builder-authored project code separately from the authenticated
// engine. Ordinary session checks retain their existing login shell and environment behavior.
func runLoopChecksFor(r *loopRun, cmds []string, logPath string) loopCheckRound {
	// A pinned image is an explicit request, so it applies to every loop, not only to batches.
	if r.Config != nil && r.Config.ChecksContainer != "" {
		return containerCheckRunner(r.Repo, r.Config.ChecksContainer, r.Config.ChecksNetwork, cmds, logPath)
	}
	if builderDriven(r) {
		return builderCheckRunner(r.Repo, cmds, logPath, checksEnv(true))
	}
	return runLoopChecksEnv(r.Repo, cmds, logPath, checksEnv(false))
}

// State-machine unit tests substitute this boundary; native sandbox integration
// tests exercise the real runner, including hosts where namespace creation fails.
var builderCheckRunner = func(root string, cmds []string, logPath string, env []string) loopCheckRound {
	return runLoopChecksMode(root, cmds, logPath, env, true)
}

// containerCheckRunner is a variable so state-machine tests can substitute it.
var containerCheckRunner = runContainerChecks

// checksEnv keeps the person's environment (tokens included: their tests may need them) but not the
// identifiers that let a process act as the session. scrubbed also drops credentials and the
// channels to other systems, as for reviewers (secretEnv).
func checksEnv(scrubbed bool) []string {
	env := withoutEnv(os.Environ(), "PARTYLINE_SESSION_KEY", "TMUX", "TMUX_PANE")
	if !scrubbed {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !secretEnv.MatchString(k) {
			out = append(out, kv)
		}
	}
	return out
}

func runLoopChecksEnv(root string, cmds []string, logPath string, env []string) loopCheckRound {
	return runLoopChecksMode(root, cmds, logPath, env, false)
}

func runLoopChecksMode(root string, cmds []string, logPath string, env []string, isolated bool) loopCheckRound {
	var out loopCheckRound
	before, _ := workTreeID(root)
	log, _ := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if log != nil {
		defer log.Close()
	}
	scratch := ""
	var scratchErr error
	if isolated {
		var release func()
		scratch, release, scratchErr = newScratch("ptln-check-round-*", "")
		defer release()
	}
	for _, c := range cmds {
		if scratchErr != nil {
			out.Checks = append(out.Checks, loopCheck{Cmd: c, Exit: -1, Infra: true, Tail: "isolated check cache unavailable: " + scratchErr.Error()})
		} else {
			out.Checks = append(out.Checks, runLoopCheckMode(root, c, log, env, isolated, scratch))
		}
	}
	after, _ := workTreeID(root)
	out.Tree, out.Stale = after, before == "" || before != after
	return out
}

func runLoopCheck(root, cmd string, log *os.File, env []string) loopCheck {
	return runLoopCheckMode(root, cmd, log, env, false)
}

func runLoopCheckMode(root, cmd string, log *os.File, env []string, isolated bool, sharedScratch ...string) loopCheck {
	ctx, cancel := context.WithTimeout(context.Background(), loopCheckTimeout)
	defer cancel()
	argv := loopCheckCommand(root, cmd)
	if isolated {
		scratch := ""
		var err error
		if len(sharedScratch) > 0 {
			scratch = sharedScratch[0]
		}
		if scratch == "" {
			var release func()
			scratch, release, err = newScratch("ptln-check-*", "")
			defer release()
		}
		if err == nil {
			argv, env, err = isolatedCheckCommand(root, cmd, scratch, env)
		}
		if err != nil {
			res := loopCheck{Cmd: cmd, Exit: -1, Infra: true, Tail: "isolated check could not start: " + err.Error()}
			if log != nil {
				fmt.Fprintf(log, "\n$ %s\n%s\n", cmd, res.Tail)
			}
			return res
		}
	}
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir = root
	c.Env = env
	groupSpawn(c)
	start := time.Now()
	output, err := c.CombinedOutput()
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
	}
	if isolated && err != nil && ctx.Err() == nil && checkAccessDenied(string(output)) {
		res.Exit, res.Infra = -1, true
		res.Tail = "isolated check needs denied host access; " + checkAccessHint(string(output)) + "\n" + res.Tail
	}
	if log != nil {
		fmt.Fprintf(log, "\n$ %s   (exit %d, %ds)\n%s", cmd, res.Exit, res.Seconds, output)
	}
	return res
}

// workTreeID is the tree id of root's working tree now, without exporting it. Two equal ids mean
// nothing under review changed.
func workTreeID(root string) (string, error) {
	tmp, err := os.MkdirTemp("", "ptln-tree-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	return writeWorkTree(root, filepath.Join(tmp, "index"))
}

// newFailures are checks that fail now and did not fail at baseline. A check failing on the base
// commit already is the repository's problem, not the run's.
func newFailures(now, baseline []loopCheck) []loopCheck {
	failedBefore := map[string]loopCheck{}
	for _, c := range baseline {
		if c.Exit != 0 {
			failedBefore[c.Cmd] = c
		}
	}
	var out []loopCheck
	for _, c := range now {
		if before, ok := failedBefore[c.Cmd]; c.Exit != 0 && (!ok || !knownCheckFailure(c, before)) {
			out = append(out, c)
		}
	}
	return out
}

var checkFailureLine = regexp.MustCompile(`(?m)^\s*(?:--- FAIL: (\S+)|not ok \d+ - (.*?))(?: \([^\n]+\))?[ \t]*$`)
var goPackageFailureLine = regexp.MustCompile(`(?m)^FAIL[ \t]+(\S+)[ \t]+\[((?:build|setup) failed)\][ \t]*$`)

func checkFailureNames(output string) []string {
	output = stripColours(output)
	var names []string
	for _, match := range checkFailureLine.FindAllStringSubmatch(output, -1) {
		if name := strings.TrimSpace(match[1] + match[2]); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, match := range goPackageFailureLine.FindAllStringSubmatch(output, -1) {
		if name := match[2] + ": " + match[1]; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func knownCheckFailure(now, before loopCheck) bool {
	if now.Exit <= 0 || now.Exit != before.Exit || now.Infra || before.Infra {
		return false
	}
	if len(now.Failures) == 0 || len(before.Failures) == 0 {
		return now.Tail == before.Tail
	}
	for _, failure := range now.Failures {
		if !slices.Contains(before.Failures, failure) {
			return false
		}
	}
	return true
}

func withoutEnv(env []string, drop ...string) []string {
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, d := range drop {
			if k == d {
				keep = false
			}
		}
		if keep {
			out = append(out, kv)
		}
	}
	return out
}

func tailText(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Denied operations are infrastructure failures: treating them as pre-existing
// failing tests would silently accept a baseline in which no meaningful test ran.
func checkAccessDenied(output string) bool {
	text := strings.ToLower(output)
	for _, phrase := range []string{"operation not permitted", "permission denied", "network is unreachable", "network unreachable"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// checkAccessHint names the setting that fixes a sandbox denial, from what the check tried.
func checkAccessHint(output string) string {
	text := strings.ToLower(output)
	switch {
	case strings.Contains(text, "dial tcp 127.0.0.1:") || strings.Contains(text, "dial tcp [::1]:") || strings.Contains(text, "connect: operation not permitted"):
		return "the check connects to a service on this machine; run checks in a container (\"checks_container\") on an internal Docker network with that service attached (\"checks_network\"), and address it by container name"
	case strings.Contains(text, "bind:") || strings.Contains(text, "httptest") || strings.Contains(text, "listen tcp"):
		return "tests start local servers, which the host sandbox cannot allow; set \"checks_container\" to a pinned image in the loop config so checks get their own loopback"
	default:
		return "use offline fixtures, or run checks in a container (\"checks_container\")"
	}
}
