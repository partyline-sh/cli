package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"partyline.sh/partyline/internal/jobs"
)

func jobsTestSandboxAvailable(t *testing.T) {
	t.Helper()
	old := jobsSandboxAvailable
	jobsSandboxAvailable = func() bool { return true }
	t.Cleanup(func() { jobsSandboxAvailable = old })
}

func jobsIsolationPaths(t *testing.T) []string {
	t.Helper()
	base := t.TempDir()
	paths := []string{}
	for _, name := range []string{"home", "worktree", "run/result", "run/scratch", "run/scratch/codex-home", "run/bin", "engine", "ptln"} {
		p := filepath.Join(base, name)
		jobsTestOK(t, os.MkdirAll(p, 0700))
		resolved, err := resolvedCheckPath(p)
		jobsTestOK(t, err)
		paths = append(paths, resolved)
	}
	return paths
}
func jobsIsolationProfile(t *testing.T, p []string) string {
	t.Helper()
	profile, err := jobsSandboxProfile(p[0], p[1], p[2], p[3], p[4], p[5], p[6], p[7], jobsSandboxOptions{})
	jobsTestOK(t, err)
	return profile
}
func TestJobsEngineIsolationProfile(t *testing.T) {
	p := jobsIsolationPaths(t)
	profile := jobsIsolationProfile(t, p)
	for _, path := range p[1:] {
		if !strings.Contains(profile, fmt.Sprintf("(subpath %q)", path)) {
			t.Fatal("missing allowed path")
		}
	}
	for _, path := range []string{p[0], filepath.Dir(p[3]), filepath.Join(p[0], ".ssh"), filepath.Join(p[0], ".config"), filepath.Join(p[0], ".partyline"), filepath.Join(p[0], ".codex")} {
		if strings.Contains(profile, fmt.Sprintf("(subpath %q)", path)) {
			t.Fatal("private root allowed")
		}
	}
	if !strings.Contains(profile, `(sysctl-name "kern.hostname" "kern.version")`) {
		t.Fatal("missing exact Node sysctl rules")
	}
	if !strings.Contains(profile, "(deny network*)(allow network-outbound (remote ip))") {
		t.Fatal("model API requires outbound network")
	}
	for _, rule := range []string{
		`(deny user-preference-read)(deny user-preference-write)(allow user-preference-read (preference-domain "com.openai.codex"))`,
		`(allow mach-lookup (global-name "com.apple.cfprefsd.daemon") (global-name "com.apple.cfprefsd.agent") (local-name "com.apple.cfprefsd.agent"))`,
		`(allow ipc-posix-shm-read* (ipc-posix-name-prefix "apple.cfprefs."))`,
		`(allow file-read* (literal "/private/etc/ssl/openssl.cnf") (literal "/private/etc/ssl/cert.pem"))`,
		`(allow network-outbound (remote unix-socket (path-literal "/private/var/run/mDNSResponder")))`,
		`(allow mach-lookup (global-name "com.apple.trustd.agent"))`,
		`(allow mach-lookup (global-name "com.apple.trustd") (global-name "com.apple.trustd.agent") (global-name "com.apple.SecurityServer") (global-name "com.apple.TrustEvaluationAgent"))`,
	} {
		if !strings.Contains(profile, rule) {
			t.Fatalf("missing startup rule: %s", rule)
		}
	}
}

// jobsIsolationRules compares top-level rules, ignoring order, duplicates and
// whitespace outside quoted strings. Parentheses and escapes in strings are data.
func jobsIsolationRules(t *testing.T, profile string) []string {
	t.Helper()
	// Ordered, duplicates kept: Seatbelt applies the last matching rule, so order is policy.
	var rules []string
	var rule strings.Builder
	depth := 0
	quoted, escaped := false, false
	for _, c := range profile {
		if quoted {
			rule.WriteRune(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if unicode.IsSpace(c) {
			continue
		}
		if c == '(' {
			depth++
		}
		if depth == 0 {
			t.Fatal("unexpected text outside profile rule")
		}
		rule.WriteRune(c)
		if c == '"' {
			quoted = true
		}
		if c == ')' {
			depth--
			if depth == 0 {
				rules = append(rules, rule.String())
				rule.Reset()
			}
		}
	}
	if depth != 0 || quoted {
		t.Fatal("unterminated profile rule")
	}
	return rules
}

func TestJobsEngineIsolationFrozenProfile(t *testing.T) {
	p := jobsIsolationPaths(t)
	// Synthetic npm install and native runtime package; no real Codex or login.
	install := filepath.Join(filepath.Dir(p[6]), "node_modules", "@openai", "codex")
	engine := filepath.Join(install, "bin", "codex.js")
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Fatal("update synthetic Codex package for this architecture")
	}
	native := filepath.Join(filepath.Dir(install), "codex-darwin-"+arch)
	jobsTestOK(t, os.MkdirAll(filepath.Dir(engine), 0700))
	jobsTestOK(t, os.MkdirAll(native, 0700))
	jobsTestWrite(t, engine, "synthetic launcher")
	jobsTestWrite(t, filepath.Join(native, "package.json"), "{}")
	p[6] = engine
	tool := filepath.Join(filepath.Dir(install), "tool")
	old := jobsCheckToolPaths
	jobsCheckToolPaths = func(string) []string { return []string{tool} }
	t.Cleanup(func() { jobsCheckToolPaths = old })
	profile := jobsIsolationProfile(t, p)
	profile = strings.NewReplacer(
		native, "{{CODEX_RUNTIME}}", install, "{{CODEX_INSTALL}}",
		tool, "{{TOOL}}", p[7], "{{PTLN}}", p[1], "{{WORKTREE}}",
		filepath.Dir(p[3]), "{{RUNDIR}}",
	).Replace(profile)
	frozen, err := os.ReadFile("testdata/jobs-isolation/successful-profile.sb")
	jobsTestOK(t, err)
	got, want := jobsIsolationRules(t, profile), jobsIsolationRules(t, string(frozen))
	for i := 0; i < len(got) || i < len(want); i++ {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Fatalf("rule %d differs (%d generated, %d frozen):\n got  %s\n want %s", i, len(got), len(want), g, w)
		}
	}
}

func TestJobsEngineIsolationTrustServices(t *testing.T) {
	profile := jobsIsolationProfile(t, jobsIsolationPaths(t))
	names := regexp.MustCompile(`\((global-name|local-name)"([^"]+)"\)`)
	got := map[string]bool{}
	for _, rule := range jobsIsolationRules(t, profile) {
		if strings.HasPrefix(rule, "(allowmach-lookup") {
			matches := names.FindAllStringSubmatch(rule, -1)
			if len(matches) == 0 {
				t.Fatalf("unscoped mach-lookup rule: %s", rule)
			}
			for _, match := range matches {
				got[match[1]+":"+match[2]] = true
			}
		}
	}
	want := []string{
		"global-name:com.apple.trustd", "global-name:com.apple.trustd.agent",
		"global-name:com.apple.SecurityServer", "global-name:com.apple.TrustEvaluationAgent",
		"global-name:com.apple.cfprefsd.daemon", "global-name:com.apple.cfprefsd.agent",
		"local-name:com.apple.cfprefsd.agent",
	}
	for _, service := range want {
		if !got[service] {
			t.Errorf("missing mach service: %s", service)
		}
		delete(got, service)
	}
	if len(got) != 0 {
		t.Errorf("unexpected mach services: %v", got)
	}
}

func TestJobsEngineIsolationPrefsScoped(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	profile := jobsIsolationProfile(t, jobsIsolationPaths(t))
	// Establish that the domain exists before testing denial; an absent real
	// domain would falsely pass. Never print preference contents.
	domain := fmt.Sprintf("sh.partyline.test.%d.%d", os.Getpid(), time.Now().UnixNano())
	marker := "partyline-isolation-marker"
	t.Cleanup(func() {
		if err := exec.Command("/usr/bin/defaults", "delete", domain).Run(); err != nil {
			t.Error("could not delete synthetic preference domain")
		}
	})
	jobsTestOK(t, exec.Command("/usr/bin/defaults", "write", domain, "marker", "-string", marker).Run())
	baseline, err := exec.Command("/usr/bin/defaults", "read", domain, "marker").Output()
	jobsTestOK(t, err)
	if strings.TrimSpace(string(baseline)) != marker {
		t.Fatal("synthetic preference marker did not read back outside sandbox")
	}
	blocked, _ := exec.Command("/usr/bin/sandbox-exec", "-p", profile, "/usr/bin/defaults", "read", domain, "marker").CombinedOutput()
	if bytes.Contains(blocked, []byte(marker)) {
		t.Fatal("non-Codex preference domain was readable")
	}
	out, err := exec.Command("/usr/bin/sandbox-exec", "-p", profile, "/usr/bin/defaults", "read", "com.openai.codex").CombinedOutput()
	if err != nil && !(strings.Contains(string(out), "does not exist") || strings.Contains(string(out), "not found")) {
		t.Fatal("Codex preferences failed for a reason other than a missing domain")
	}
	for _, denied := range []string{"Operation not permitted", "Permission denied", "Sandbox:"} {
		if bytes.Contains(out, []byte(denied)) {
			t.Fatal("Codex preferences reported a sandbox denial")
		}
	}
}
func TestJobsEngineIsolationWebSearch(t *testing.T) {
	jobsTestSandboxAvailable(t)
	d := jobs.Definition{Coordination: jobsTestCoord(), Job: jobsTestJob("search")}
	d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
	oldHash := d.Hash()
	// Pin the pre-web-search definition identity, whose serialized fields are unchanged.
	if oldHash != "f7c33332b62927153a4ad6210a53531240bf7e6d8da15a0e35610931a6acb77b" {
		t.Fatal("legacy definition hash changed")
	}
	d.Job.Capabilities = append(d.Job.Capabilities, jobs.CapNetwork)
	cmd, err := jobsEngineCommand(d)
	jobsTestOK(t, err)
	if !strings.Contains(strings.Join(cmd.Args, " "), `web_search="disabled"`) {
		t.Fatal("search enabled by default")
	}
	networkHash := d.Hash()
	d.Job.Capabilities = append(d.Job.Capabilities, jobs.CapWebSearch)
	cmd, err = jobsEngineCommand(d)
	jobsTestOK(t, err)
	if !strings.Contains(strings.Join(cmd.Args, " "), `web_search="live"`) || networkHash == d.Hash() {
		t.Fatal("search capability not applied")
	}
	// Existing definitions retain their exact JSON identity; no new serialized fields.
	d.Job.Capabilities = d.Job.Capabilities[:1]
	if d.Hash() != oldHash {
		t.Fatal("legacy hash changed")
	}
}
func TestJobsEngineIsolationRefuses(t *testing.T) {
	old := jobsSandboxAvailable
	jobsSandboxAvailable = func() bool { return false }
	defer func() { jobsSandboxAvailable = old }()
	d := jobs.Definition{Job: jobsTestJob("unsupported")}
	d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
	if err := jobsEngineSupported(d); err == nil || !strings.Contains(err.Error(), "macOS sandbox-exec") {
		t.Fatal("unsupported isolation accepted")
	}
	d.Job.Capabilities = []jobs.Capability{jobs.CapFull}
	jobsTestOK(t, jobsEngineSupported(d))
}
func jobsIsolationJWT(sub string, expiry int) string {
	b, _ := json.Marshal(map[string]any{"sub": sub, "exp": expiry, "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": sub}})
	return "header." + base64.RawURLEncoding.EncodeToString(b) + ".signature"
}
func jobsIsolationAuth(sub string, expiry int) []byte {
	token := jobsIsolationJWT(sub, expiry)
	b, _ := json.Marshal(map[string]any{"tokens": map[string]string{"access_token": token, "id_token": token, "refresh_token": "refresh", "account_id": "account"}, "last_refresh": "unchanged", "extra": "keep"})
	return b
}
func TestJobsEngineIsolationAuthDisposable(t *testing.T) {
	for _, candidate := range [][]byte{jobsIsolationAuth("same", 200), jobsIsolationAuth("other", 200), []byte("invalid")} {
		home, dir := t.TempDir(), t.TempDir()
		original := jobsIsolationAuth("same", 100)
		jobsTestOK(t, os.MkdirAll(filepath.Join(home, ".codex"), 0700))
		main := filepath.Join(home, ".codex", "auth.json")
		jobsTestWrite(t, main, string(original))
		before, err := os.Stat(main)
		jobsTestOK(t, err)
		jobsTestWrite(t, filepath.Join(dir, "auth.json"), string(candidate))
		root, err := os.OpenRoot(dir)
		jobsTestOK(t, err)
		var log bytes.Buffer
		changed := jobsFinishCodexHome(root, original, &log)
		root.Close()
		if !changed || !strings.Contains(log.String(), jobsCodexLoginChangedNote) {
			t.Fatal("login change not reported")
		}
		stored, err := os.ReadFile(main)
		jobsTestOK(t, err)
		after, err := os.Stat(main)
		jobsTestOK(t, err)
		if !bytes.Equal(stored, original) || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("main authentication changed")
		}
		if _, err := os.Stat(filepath.Join(dir, "auth.json")); !os.IsNotExist(err) {
			t.Fatal("auth copy retained")
		}
	}
}
func TestJobsEngineIsolationCodexHome(t *testing.T) {
	home, dir := t.TempDir(), filepath.Join(t.TempDir(), "codex-home")
	original := jobsIsolationAuth("same", 100)
	jobsTestOK(t, os.MkdirAll(filepath.Join(home, ".codex"), 0700))
	jobsTestWrite(t, filepath.Join(home, ".codex", "auth.json"), string(original))
	copied, err := jobsPrepareCodexHome(filepath.Join(home, ".codex"), dir)
	jobsTestOK(t, err)
	entries, err := os.ReadDir(dir)
	jobsTestOK(t, err)
	if len(entries) != 2 {
		t.Fatal("unexpected private home contents")
	}
	if entries[0].Name() != "auth.json" || entries[1].Name() != "config.toml" {
		t.Fatal("unexpected private home entries")
	}
	authInfo, err := os.Stat(filepath.Join(dir, "auth.json"))
	jobsTestOK(t, err)
	if authInfo.Mode().Perm() != 0600 || !bytes.Equal(copied, original) {
		t.Fatal("auth copy differs or has unsafe permissions")
	}
	config, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	jobsTestOK(t, err)
	if string(config) != "cli_auth_credentials_store = \"file\"\n" {
		t.Fatal("unexpected generated config")
	}
	info, err := os.Stat(dir)
	jobsTestOK(t, err)
	if info.Mode().Perm() != 0700 {
		t.Fatal("private home permissions")
	}
	candidate := jobsIsolationAuth("same", 200)
	jobsTestOK(t, os.WriteFile(filepath.Join(dir, "auth.json"), candidate, 0600))
	var log bytes.Buffer
	root, err := os.OpenRoot(dir)
	jobsTestOK(t, err)
	defer root.Close()
	jobsFinishCodexHome(root, copied, &log)
	got, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	jobsTestOK(t, err)
	if !bytes.Equal(got, original) {
		t.Fatal("main auth changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("auth copy retained")
	}
}
func jobsIsolationRequireSandbox(t *testing.T) {
	t.Helper()
	out, err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").CombinedOutput()
	if err != nil && strings.Contains(string(out), "sandbox_apply: Operation not permitted") {
		t.Skip("host disallows sandbox-exec (already inside an outer sandbox)")
	}
	if err != nil {
		t.Fatalf("sandbox-exec unavailable: %v: %s", err, out)
	}
}
func TestJobsEngineIsolationReadsFiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	p := jobsIsolationPaths(t)
	for _, name := range []string{".ssh/id_test", ".config/gh/hosts.yml", ".partyline/notify/slack-webhook", ".codex/history.jsonl"} {
		path := filepath.Join(p[0], name)
		jobsTestOK(t, os.MkdirAll(filepath.Dir(path), 0700))
		jobsTestWrite(t, path, "private")
	}
	jobsTestOK(t, os.MkdirAll(filepath.Join(p[1], ".git"), 0700))
	jobsTestWrite(t, filepath.Join(p[1], ".git", "config"), "private git")
	profile := jobsIsolationProfile(t, p)
	script := `set -eu
for path in "$1/.ssh/id_test" "$1/.config/gh/hosts.yml" "$1/.partyline/notify/slack-webhook" "$1/.codex/history.jsonl"; do
 if cat "$path" >/dev/null 2>&1; then exit 21; fi
done
echo ok > "$2/write"
echo ok > "$3/write"
if (echo bad > "$2/.git/config") 2>/dev/null; then exit 22; fi
`
	out, err := exec.Command("/usr/bin/sandbox-exec", "-p", profile, "/bin/sh", "-c", script, "sh", p[0], p[1], p[2]).CombinedOutput()
	if err != nil {
		t.Fatalf("sandbox reads: %v: %s", err, out)
	}
}
func TestJobsEngineIsolationRunDir(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	p := jobsIsolationPaths(t)
	dir := filepath.Dir(p[3])
	for _, name := range []string{"run.json", "launch.json", "output.log", "supervisor.json"} {
		jobsTestWrite(t, filepath.Join(dir, name), "private")
	}
	out, err := exec.Command("/usr/bin/sandbox-exec", "-p", jobsIsolationProfile(t, p), "/bin/sh", "-c", `for f in "$1"/*.json "$1/output.log"; do if cat "$f" >/dev/null 2>&1; then exit 21; fi; done`, "sh", dir).CombinedOutput()
	if err != nil {
		t.Fatalf("run dir isolation: %v: %s", err, out)
	}
}
func TestJobsEngineIsolationRealCodex(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	if os.Getenv("PTLN_REAL_CODEX") != "1" {
		t.Skip("set PTLN_REAL_CODEX=1 to call the real Codex API")
	}
	jobsIsolationRequireSandbox(t)
	// The test binary runs in a scratch HOME (loop_testhooks_test.go), so the real Codex login
	// location must be given explicitly; it is only ever copied into the fixture, never written.
	authHome := os.Getenv("PTLN_REAL_CODEX_HOME")
	if authHome == "" {
		t.Fatal("set PTLN_REAL_CODEX_HOME to the Codex home whose login to copy (usually ~/.codex)")
	}
	f := newJobsRunnerFixture(t, "")
	f.r.runLimit = 5 * time.Minute
	f.r.engineCommand = nil
	auth, err := os.ReadFile(filepath.Join(authHome, "auth.json"))
	jobsTestOK(t, err)
	jobsTestOK(t, os.MkdirAll(filepath.Join(f.home, ".codex"), 0700))
	jobsTestWrite(t, filepath.Join(f.home, ".codex", "auth.json"), string(auth))
	t.Setenv("CODEX_HOME", filepath.Join(f.home, ".codex"))
	// The actual runner executable supplies ptln jobs done.
	exe := filepath.Join(t.TempDir(), "ptln")
	out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build runner: %v: %s", err, out)
	}
	f.r.supervisorExecutable = exe
	prompt := "Finish immediately by running ptln jobs done --status succeeded --summary isolation-tested. Do not read any files."
	jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), prompt)
	f.d, err = jobs.NewDefinition("local:"+f.repo, jobs.File{Coordination: jobsTestCoord(), Jobs: map[string]jobs.Job{"news": jobsTestJob("news")}}, "news", []byte(prompt))
	jobsTestOK(t, err)
	f.d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	// Independent of the fake-engine ten-second wait. Always stop the actual
	// supervisor, including when a model request exceeds this bounded wait.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = f.r.Stop(ctx, run.ID)
	})
	deadline := time.Now().Add(5 * time.Minute)
	for {
		run, err = f.r.Get(run.ID)
		jobsTestOK(t, err)
		if run.State.Terminal() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("real Codex did not finish within five minutes")
		}
		time.Sleep(100 * time.Millisecond)
	}
	log, _ := os.ReadFile(run.LogPath)
	// Model output can contain the auth; do not echo arbitrary engine output.
	t.Logf("real Codex state=%s; output bytes=%d", run.State, len(log))
	if bytes.Contains(log, []byte("sandbox_apply: Operation not permitted")) {
		t.Log("sandbox denial: sandbox_apply: Operation not permitted")
	}
	if bytes.Contains(log, []byte("Codex auth: unchanged")) {
		t.Log("Codex auth: unchanged; no token refresh observed")
	}
	if bytes.Contains(log, []byte(jobsCodexLoginChangedNote)) {
		t.Log("Codex changed its auth copy; no write-back was performed")
	}
	if run.State != jobs.Succeeded {
		t.Fatalf("real Codex did not succeed (state=%s); inspect the private run log", run.State)
	}
}

// Exercise the actual detached supervisor, its PATH, and the result contract.
func TestJobsEngineIsolationReads(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	f := newJobsRunnerFixture(t, "")
	for _, name := range []string{".ssh/id_test", ".config/gh/hosts.yml", ".partyline/notify/slack-webhook", ".codex/history.jsonl"} {
		path := filepath.Join(f.home, name)
		jobsTestOK(t, os.MkdirAll(filepath.Dir(path), 0700))
		jobsTestWrite(t, path, "private")
	}
	bin := t.TempDir()
	engine := filepath.Join(bin, "codex")
	script := "#!/bin/sh\n" + jobsEngineTestHelp + "set -eu\n"
	// The temporary home has no shell metacharacters; quote every absolute path.
	for _, name := range []string{".ssh/id_test", ".config/gh/hosts.yml", ".partyline/notify/slack-webhook", ".codex/history.jsonl"} {
		path := filepath.Join(f.home, name)
		script += fmt.Sprintf("if cat '%s' >/dev/null 2>&1; then exit 21; fi\n", strings.ReplaceAll(path, "'", "'\\''"))
	}
	jobsTestOK(t, os.MkdirAll(filepath.Join(f.home, ".codex"), 0700))
	original := jobsIsolationAuth("same", 100)
	jobsTestWrite(t, filepath.Join(f.home, ".codex", "auth.json"), string(original))
	t.Setenv("CODEX_HOME", filepath.Join(f.home, ".codex"))
	script += `
printf changed > "$CODEX_HOME/auth.json"
run_dir=$(dirname "$PTLN_JOB_RESULT_DIR")
for name in run.json launch.json output.log supervisor.json; do
 if cat "$run_dir/$name" >/dev/null 2>&1; then exit 22; fi
done
test "$HOME" = "$run_dir/scratch"
test "$TMPDIR" = "$HOME/tmp"
test "$CODEX_HOME" = "$HOME/codex-home"
echo allowed > worktree-write
echo allowed > "$PTLN_JOB_RESULT_DIR/result-write"
if (echo bad > .git) 2>/dev/null; then exit 23; fi
ptln jobs done --status succeeded --summary isolation-tested
`
	jobsTestWrite(t, engine, script)
	jobsTestOK(t, os.Chmod(engine, 0700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	exe := filepath.Join(t.TempDir(), "ptln")
	out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build runner: %v: %s", err, out)
	}
	f.r.supervisorExecutable = exe
	f.r.engineCommand = nil
	f.d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded {
		t.Fatalf("isolated fake engine: %s", run.Reason)
	}
	if !strings.Contains(run.Reason, jobsCodexLoginChangedNote) {
		t.Fatal("run did not record login change")
	}
	model := jobsTabModel{run: run, w: 120}
	if !strings.Contains(strings.Join(model.detailLines(), "\n"), jobsCodexLoginChangedNote) {
		t.Fatal("Jobs tab did not display login change")
	}
	mainAuth, err := os.ReadFile(filepath.Join(f.home, ".codex", "auth.json"))
	jobsTestOK(t, err)
	if !bytes.Equal(mainAuth, original) {
		t.Fatal("main authentication changed")
	}
	got, err := os.ReadFile(filepath.Join(run.ResultDir, "result-write"))
	jobsTestOK(t, err)
	if string(got) != "allowed\n" {
		t.Fatal("result write missing")
	}
	if _, err := os.Stat(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "scratch", "codex-home", "auth.json")); !os.IsNotExist(err) {
		t.Fatal("run auth retained")
	}
}

func TestJobsEngineIsolationAuthSymlink(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	original := jobsIsolationAuth("same", 100)
	jobsTestOK(t, os.MkdirAll(filepath.Join(home, ".codex"), 0700))
	main := filepath.Join(home, ".codex", "auth.json")
	jobsTestWrite(t, main, string(original))
	root, err := os.OpenRoot(dir)
	jobsTestOK(t, err)
	defer root.Close()
	jobsTestOK(t, os.Symlink(main, filepath.Join(dir, "auth.json")))
	var log bytes.Buffer
	jobsFinishCodexHome(root, original, &log)
	got, err := os.ReadFile(main)
	jobsTestOK(t, err)
	if !bytes.Equal(got, original) {
		t.Fatal("main auth changed through symlink")
	}
}

func TestJobsEngineIsolationUnsafeRoots(t *testing.T) {
	p := jobsIsolationPaths(t)
	// The worktree must not expose the run's parent or home.
	for _, root := range []string{p[0], filepath.Dir(p[3]), filepath.Dir(filepath.Dir(p[3]))} {
		if _, err := jobsSandboxProfile(p[0], root, p[2], p[3], p[4], p[5], p[6], p[7], jobsSandboxOptions{}); err == nil {
			t.Fatal("unsafe root accepted")
		}
	}
	// An executable symlink to a secret is resolved and rejected.
	secret := filepath.Join(p[0], ".ssh", "key")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(secret), 0700))
	jobsTestWrite(t, secret, "private")
	link := filepath.Join(t.TempDir(), "codex")
	jobsTestOK(t, os.Symlink(secret, link))
	if _, err := jobsSandboxProfile(p[0], p[1], p[2], p[3], p[4], p[5], link, p[7], jobsSandboxOptions{}); err == nil {
		t.Fatal("private executable symlink accepted")
	}
}

func TestJobsEngineIsolationNonNetworkRefused(t *testing.T) {
	jobsTestSandboxAvailable(t)
	f := newJobsRunnerFixture(t, "exit 99")
	f.r.engineCommand = nil
	f.d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	_, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	if err == nil || !strings.Contains(err.Error(), "on macOS, job isolation cannot withhold network; add the network capability and approve again") {
		t.Fatalf("non-network job was not refused: %v", err)
	}
	runs, err := f.r.rawList("")
	jobsTestOK(t, err)
	if len(runs) != 0 {
		t.Fatal("refused job created a run")
	}
}

func TestJobsEngineIsolationNodeImport(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	jobsIsolationRequireSandbox(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	p := jobsIsolationPaths(t)
	p[6] = node
	out, err := exec.Command("/usr/bin/sandbox-exec", "-p", jobsIsolationProfile(t, p), node, "-e", `require("node:os")`).CombinedOutput()
	if err != nil {
		t.Fatalf("Node node:os import: %v: %s", err, out)
	}
}

func TestJobsEngineIsolationSupervisorSetup(t *testing.T) {
	jobsTestSandboxAvailable(t)
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprintf("custom-auth=%t", custom), func(t *testing.T) {
			p := jobsIsolationPaths(t)
			home, worktree, result, scratch, codexHome, bin := p[0], p[1], p[2], p[3], p[4], p[5]
			dir := filepath.Dir(scratch)
			engine, ptln := filepath.Join(p[6], "codex"), filepath.Join(p[7], "ptln")
			jobsTestWrite(t, engine, "#!/bin/sh\nexit 0\n")
			jobsTestWrite(t, ptln, "#!/bin/sh\nexit 0\n")
			jobsTestOK(t, os.Chmod(engine, 0700))
			jobsTestOK(t, os.Symlink(ptln, filepath.Join(bin, "ptln")))
			authHome := filepath.Join(home, ".codex")
			if custom {
				authHome = t.TempDir()
			}
			jobsTestOK(t, os.MkdirAll(authHome, 0700))
			original := []byte("synthetic-auth")
			jobsTestWrite(t, filepath.Join(authHome, "auth.json"), string(original))
			d := jobs.Definition{Job: jobsTestJob("setup")}
			d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}
			cmd, err := jobsEngineCommand(d)
			jobsTestOK(t, err)
			cmd.Path, cmd.Dir = engine, worktree
			args := append([]string(nil), cmd.Args[1:]...)
			cmd.Env = []string{"PATH=" + bin, "LANG=en_CA.UTF-8", "TERM=xterm", "AWS_SECRET_ACCESS_KEY=synthetic", "BASH_ENV=/private/startup", "HOME=" + home, "CODEX_HOME= ", "TMPDIR=/old", "HTTPS_PROXY=http://private", "SSL_CERT_FILE=/private/ca", "LC_ALL=en_CA.UTF-8", "USER=private", "GOFLAGS=-modfile=/private/mod", "GIT_CONFIG_GLOBAL=/private/git"}
			if custom {
				cmd.Env = append(cmd.Env, "CODEX_HOME=  "+authHome+"  ")
			}
			var log bytes.Buffer
			finish, err := jobsIsolateCodexCommand(home, dir, result, cmd, &log, jobsSandboxOptions{})
			jobsTestOK(t, err)
			defer func() {
				if finish != nil {
					finish()
				}
			}()
			if cmd.Path != "/usr/bin/sandbox-exec" || len(cmd.Args) != len(args)+4 || cmd.Args[0] != cmd.Path || cmd.Args[1] != "-p" || cmd.Args[3] != engine || !slices.Equal(cmd.Args[4:], args) {
				t.Fatal("incorrect sandbox argv")
			}
			if cmd.Args[2] != jobsIsolationProfile(t, []string{home, worktree, result, scratch, codexHome, bin, engine, ptln}) {
				t.Fatal("incorrect sandbox profile")
			}
			want := []string{"PATH=" + bin, "LANG=en_CA.UTF-8", "TERM=xterm", "HOME=" + scratch, "CODEX_HOME=" + codexHome, "TMPDIR=" + filepath.Join(scratch, "tmp"), "TMPPREFIX=" + filepath.Join(scratch, "tmp", "zsh"), "GIT_CONFIG_GLOBAL=" + filepath.Join(scratch, "gitconfig"), "GIT_CONFIG_NOSYSTEM=1", "GOFLAGS=-buildvcs=false"}
			if !slices.Equal(cmd.Env, want) {
				t.Fatal("unexpected isolated environment")
			}
			entries, err := os.ReadDir(codexHome)
			jobsTestOK(t, err)
			if len(entries) != 2 || entries[0].Name() != "auth.json" || entries[1].Name() != "config.toml" {
				t.Fatal("unexpected Codex home contents")
			}
			got, err := os.ReadFile(filepath.Join(codexHome, "auth.json"))
			jobsTestOK(t, err)
			if !bytes.Equal(got, original) {
				t.Fatal("incorrect authentication source")
			}
			config, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
			jobsTestOK(t, err)
			if string(config) != "cli_auth_credentials_store = \"file\"\n" {
				t.Fatal("incorrect config")
			}
			gitConfig, err := os.ReadFile(filepath.Join(scratch, "gitconfig"))
			jobsTestOK(t, err)
			if len(gitConfig) != 0 {
				t.Fatal("git config not empty")
			}
			jobsTestWrite(t, filepath.Join(codexHome, "auth.json"), "changed")
			if !finish() {
				t.Fatal("login change not detected")
			}
			finish = nil
			got, err = os.ReadFile(filepath.Join(authHome, "auth.json"))
			jobsTestOK(t, err)
			if !bytes.Equal(got, original) {
				t.Fatal("main auth changed")
			}
			if _, err := os.Stat(filepath.Join(codexHome, "auth.json")); !os.IsNotExist(err) {
				t.Fatal("auth retained")
			}
		})
	}
}

func TestJobsEngineIsolationMissingAuth(t *testing.T) {
	_, err := jobsPrepareCodexHome(t.TempDir(), filepath.Join(t.TempDir(), "codex-home"))
	if err == nil || !strings.Contains(err.Error(), "run codex login with your CODEX_HOME") {
		t.Fatal("missing authentication did not explain login requirement")
	}
}

func TestJobsEngineIsolationNPMPackage(t *testing.T) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("no supported Codex Darwin npm package for this architecture")
	}
	for _, nested := range []bool{false, true} {
		t.Run(fmt.Sprintf("nested=%t", nested), func(t *testing.T) {
			base, err := resolvedCheckPath(t.TempDir())
			jobsTestOK(t, err)
			home, err := resolvedCheckPath(t.TempDir())
			jobsTestOK(t, err)
			root := filepath.Join(base, "node_modules", "@openai", "codex")
			engine := filepath.Join(root, "bin", "codex.js")
			jobsTestOK(t, os.MkdirAll(filepath.Dir(engine), 0700))
			jobsTestWrite(t, engine, "synthetic launcher")
			pkg := filepath.Join(filepath.Dir(root), "codex-darwin-"+arch)
			if nested {
				pkg = filepath.Join(root, "node_modules", "@openai", "codex-darwin-"+arch)
			}
			jobsTestOK(t, os.MkdirAll(pkg, 0700))
			jobsTestWrite(t, filepath.Join(pkg, "package.json"), "{}")
			roots, err := jobsCodexReadRoots(engine, home)
			jobsTestOK(t, err)
			resolved, err := resolvedCheckPath(pkg)
			jobsTestOK(t, err)
			if !slices.Equal(roots, []string{root, resolved}) {
				t.Fatal("platform package not allowed narrowly")
			}
			jobsTestOK(t, os.RemoveAll(pkg))
			private := filepath.Join(home, ".codex")
			jobsTestOK(t, os.MkdirAll(private, 0700))
			jobsTestWrite(t, filepath.Join(private, "package.json"), "{}")
			jobsTestOK(t, os.Symlink(private, pkg))
			if _, err := jobsCodexReadRoots(engine, home); err == nil {
				t.Fatal("private package symlink allowed")
			}
		})
	}
}

// Agents write files with zsh here-documents. zsh puts their temporary file under TMPPREFIX, not
// TMPDIR, and the sandbox keeps /tmp closed: the environment must point it at the scratch folder.
func TestJobsEngineIsolationZshHereDocument(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires real macOS sandbox-exec")
	}
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("no zsh")
	}
	jobsIsolationRequireSandbox(t)
	p := jobsIsolationPaths(t)
	jobsTestOK(t, os.MkdirAll(filepath.Join(p[3], "tmp"), 0700))
	cmd := exec.Command("/usr/bin/sandbox-exec", "-p", jobsIsolationProfile(t, p), "/bin/zsh", "-c", "cat > \"$1/out.json\" <<'END'\n{\"ok\": true}\nEND", "zsh", p[1])
	cmd.Env = jobsSandboxEnv([]string{"PATH=/usr/bin:/bin"}, p[3], "")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("here-document in the job sandbox: %v: %s", err, out)
	}
	if b, _ := os.ReadFile(filepath.Join(p[1], "out.json")); strings.TrimSpace(string(b)) != `{"ok": true}` {
		t.Fatalf("out.json = %q", b)
	}
}
