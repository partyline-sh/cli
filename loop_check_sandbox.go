package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Builder-written checks execute project code, not an authenticated engine. Never
// give them login startup files, direnv, the host keychain or a network fallback.
// Engine configuration and explicitly authorized MCP tools are a separate trust boundary.
func isolatedCheckCommand(root, command, scratch string, env []string) ([]string, []string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, err
	}
	return isolatedCheckCommandAt(root, command, scratch, home, env)
}

func isolatedCheckCommandAt(root, command, scratch, home string, env []string) ([]string, []string, error) {
	argv, err := checkSandboxCommand(runtime.GOOS, root, scratch, home, command)
	if err != nil {
		return nil, nil, err
	}
	env = withoutEnv(env, "BASH_ENV", "ENV", "ZDOTDIR", "DIRENV_DIR", "DIRENV_FILE", "DIRENV_DIFF", "TMPDIR", "TMP", "TEMP", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "GH_CONFIG_DIR", "GOCACHE", "GOTMPDIR", "npm_config_cache", "PYTHONPYCACHEPREFIX")
	for key, dir := range map[string]string{"TMPDIR": "tmp", "TMP": "tmp", "TEMP": "tmp", "XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "GH_CONFIG_DIR": "gh", "GOCACHE": "go-cache", "GOTMPDIR": "tmp", "npm_config_cache": "npm-cache", "PYTHONPYCACHEPREFIX": "pycache"} {
		path := filepath.Join(scratch, dir)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, nil, err
		}
		env = append(env, key+"="+path)
	}
	env = withoutEnv(env, "GOENV")
	env = append(env, "GOENV=off")
	// Developer tools must work inside the sandbox: git (VCS stamping, tests), make, the C toolchain.
	// On macOS the user's ~/.gitconfig is unreadable here, which git treats as fatal, and the /usr/bin
	// developer tools are xcrun shims that crash (SIGTRAP) when process-info is denied. Checks get an
	// empty git config, and on macOS the real binaries behind the shims (checkToolBin).
	gitConfig := filepath.Join(scratch, "gitconfig")
	if err := os.WriteFile(gitConfig, nil, 0o600); err != nil {
		return nil, nil, err
	}
	env = withoutEnv(env, "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM")
	env = append(env, "GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1")
	// In a linked worktree git cannot read its metadata here (see isGitWorktree), so Go's VCS
	// stamping, the one thing every Go build needs from it, is turned off rather than failing.
	if isGitWorktree(root) {
		flags := "-buildvcs=false"
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "GOFLAGS="); ok && v != "" {
				flags = v + " " + flags
			}
		}
		env = append(withoutEnv(env, "GOFLAGS"), "GOFLAGS="+flags)
	}
	if bin, err := checkToolBin(runtime.GOOS, scratch); err != nil {
		return nil, nil, err
	} else if bin != "" {
		env = prependPath(env, bin)
		if !hasEnv(env, "SDKROOT") {
			if sdk := checkSDKRoot(); sdk != "" {
				env = append(env, "SDKROOT="+sdk)
			}
		}
	}
	// A missing namespace permission or invalid native profile is an infrastructure
	// failure, never a baseline test failure that later rounds may ignore.
	probe := append([]string(nil), argv...)
	probe[len(probe)-1] = "true"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	check := exec.CommandContext(ctx, probe[0], probe[1:]...)
	check.Dir, check.Env = root, env
	groupSpawn(check)
	if output, err := check.CombinedOutput(); err != nil {
		return nil, nil, fmt.Errorf("check sandbox unavailable: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	return argv, env, nil
}

func resolvedCheckPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
func insideCheckPath(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func checkSandboxCommand(system, root, scratch, home, command string) ([]string, error) {
	var err error
	root, err = resolvedCheckPath(root)
	if err != nil {
		return nil, err
	}
	scratch, err = resolvedCheckPath(scratch)
	if err != nil {
		return nil, err
	}
	home, err = resolvedCheckPath(home)
	if err != nil {
		return nil, err
	}
	if root == "/" || insideCheckPath(home, root) || insideCheckPath(root, filepath.Join(home, ".partyline")) {
		return nil, fmt.Errorf("builder checks require a project directory outside Partyline state, not a home directory or its parent")
	}
	tools := checkToolPaths(home)
	shell := []string{"/bin/sh", "-c", command}
	switch system {
	case "darwin":
		if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
			return nil, fmt.Errorf("builder checks require macOS sandbox-exec: %w", err)
		}
		q := strconv.Quote
		var p strings.Builder
		p.WriteString("(version 1)(allow default)(deny network*)(deny mach-lookup)(deny process-info*)(deny sysctl-read)(deny signal)(allow signal (target same-sandbox))")
		// A process may inspect itself, never another: Apple's linker traps without it (a check
		// that builds with cgo or a native toolchain links), and it reveals nothing about other processes.
		p.WriteString("(allow process-info* (target self))")
		p.WriteString("(deny system-fcntl (fcntl-command 80 110))")
		// Go and other runtimes need page size and CPU features. Process argv and
		// environment sysctls remain denied, as does process-info access.
		p.WriteString(`(allow sysctl-read (sysctl-name-regex #"^hw\." #"^kern\.os"))`)
		// uname(3) also reads these two; without them libraries that call it at init (Go's
		// x/sys/unix.Uname, e.g. the Snowflake driver) panic before any test runs.
		p.WriteString(`(allow sysctl-read (sysctl-name "kern.hostname" "kern.version"))`)
		p.WriteString("(deny file-read*)(allow file-read-metadata)")
		// dyld opens the root directory while locating its shared cache.
		p.WriteString(`(allow file-read* (literal "/"))`)
		systemPaths := checkSystemReadPaths
		for _, path := range append(append(systemPaths, tools...), root, scratch) {
			fmt.Fprintf(&p, "(allow file-read* (subpath %s))", q(path))
		}
		fmt.Fprintf(&p, "(deny file-write*)(allow file-write* (subpath %s) (subpath %s) (literal \"/dev/null\"))", q(root), q(scratch))
		// A check may edit build outputs, but not install hooks or alter its own Git permissions.
		fmt.Fprintf(&p, "(deny file-write* (subpath %s))", q(filepath.Join(root, ".git")))
		return append([]string{"/usr/bin/sandbox-exec", "-p", p.String()}, shell...), nil
	case "linux":
		bwrap := ""
		for _, path := range []string{"/usr/bin/bwrap", "/bin/bwrap"} {
			if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				bwrap = path
				break
			}
		}
		if bwrap == "" {
			return nil, fmt.Errorf("builder checks require bubblewrap (bwrap); install it to run isolated checks")
		}
		argv := []string{bwrap, "--unshare-user", "--unshare-pid", "--unshare-net", "--unshare-ipc", "--unshare-uts", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp"}
		for _, path := range append([]string{"/usr", "/bin", "/sbin", "/lib", "/lib64", "/opt", "/etc/alternatives", "/etc/ld.so.cache", "/etc/passwd", "/etc/group", "/etc/nsswitch.conf", "/etc/hosts", "/etc/ssl"}, tools...) {
			if _, err := os.Stat(path); err == nil {
				argv = append(argv, "--ro-bind", path, path)
			}
		}
		argv = append(argv, "--bind", root, root, "--bind", scratch, scratch)
		if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
			argv = append(argv, "--ro-bind", filepath.Join(root, ".git"), filepath.Join(root, ".git"))
		}
		argv = append(argv, "--chdir", root, "--")
		return append(argv, shell...), nil
	default:
		return nil, fmt.Errorf("isolated builder checks are not supported on %s; refusing to run without a sandbox", system)
	}
}

// Only installed tool trees are readable from the home directory. Config, tokens,
// SSH keys, other projects and shell startup files remain inaccessible. Caches written
// by the check live in its private scratch directory, not the person's shared caches.
func checkToolPaths(home string) []string {
	if resolved, err := resolvedCheckPath(home); err == nil {
		home = resolved
	}
	var paths []string
	for _, name := range []string{"go/pkg/mod", ".nvm/versions", ".local/share/mise/installs", ".local/share/fnm/node-versions", ".rustup/toolchains", ".cargo/bin", ".bun/bin", ".pyenv/versions"} {
		path, err := resolvedCheckPath(filepath.Join(home, name))
		if err == nil && path == filepath.Join(home, name) {
			paths = append(paths, path)
		}
	}
	// setup-go and other installers put Go outside the usual home tool trees.
	// Resolve the selected executable without running it unsandboxed, and grant
	// only that installation's files, never its parent or the rest of the home.
	if binary, err := exec.LookPath("go"); err == nil {
		if binary, err = resolvedCheckPath(binary); err == nil && filepath.Base(filepath.Dir(binary)) == "bin" {
			root := filepath.Dir(filepath.Dir(binary))
			if info, err := os.Stat(filepath.Join(root, "src", "runtime", "runtime.go")); err == nil && info.Mode().IsRegular() && safeCheckToolRoot(root, home) {
				paths = append(paths, root)
			}
		}
	}
	return paths
}

func safeCheckToolRoot(root, home string) bool {
	if root == "/" || insideCheckPath(home, root) {
		return false
	}
	for _, name := range []string{".partyline", ".ssh", ".config/gh", ".aws", ".azure", ".gnupg", ".codex", ".claude", "Library/Keychains"} {
		private := filepath.Join(home, name)
		if insideCheckPath(root, private) || insideCheckPath(private, root) {
			return false
		}
	}
	return true
}

// checkXcrunTools are Apple developer tools whose /usr/bin entries are xcrun shims. Under the check
// sandbox every shim crashes (SIGTRAP: process-info is denied) or fails to find its developer
// directory, so checks get the real binaries instead: git for VCS stamping and tests, make for
// project targets, the C toolchain for cgo, python3 for scripts.
var checkXcrunTools = []string{"git", "make", "cc", "clang", "c++", "clang++", "ld", "ar", "ranlib", "strip", "python3"}

// checkToolResolve finds the real binary behind a shim. It runs before isolation, so never a PATH
// lookup: only the system xcrun, with a minimal environment. A variable so tests can stand in.
var checkToolResolve = func(name string) (string, error) {
	cmd := exec.Command("/usr/bin/xcrun", "--find", name)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// checkSDKRoot is the macOS SDK path, so clang inside the sandbox doesn't call xcrun itself.
var checkSDKRoot = func() string {
	cmd := exec.Command("/usr/bin/xcrun", "--show-sdk-path")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// checkToolBin returns a scratch directory of symlinks to the real binaries behind every shimmed
// tool on PATH, or "" when there is nothing to replace. A real binary is accepted only under
// Xcode or the command line tools, paths the sandbox already lets checks read.
func checkToolBin(system, scratch string) (string, error) {
	if system != "darwin" {
		return "", nil
	}
	bin := filepath.Join(scratch, "tool-bin")
	linked := 0
	for _, name := range checkXcrunTools {
		found, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(found); err == nil {
			found = resolved
		}
		if found != "/usr/bin/"+name {
			continue // already a real binary (Homebrew, a tool tree)
		}
		real, err := checkToolResolve(name)
		if err != nil || real == "" || real == found {
			continue
		}
		if !strings.HasPrefix(real, "/Applications/Xcode.app/") && !strings.HasPrefix(real, "/Library/Developer/") {
			continue
		}
		if err := os.MkdirAll(bin, 0o700); err != nil {
			return "", err
		}
		link := filepath.Join(bin, name)
		_ = os.Remove(link)
		if err := os.Symlink(real, link); err != nil {
			return "", err
		}
		linked++
	}
	if linked == 0 {
		return "", nil
	}
	return bin, nil
}

// prependPath puts dir first on PATH in env.
func prependPath(env []string, dir string) []string {
	for i, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			out := append([]string(nil), env...)
			out[i] = "PATH=" + dir + string(os.PathListSeparator) + v
			return out
		}
	}
	return append(env, "PATH="+dir)
}

// isGitWorktree reports whether root is a linked git worktree: its .git is a file pointing at
// metadata outside root. That metadata is deliberately NOT opened to checks, because the shared
// .git/config can hold repository credentials (http.extraheader, tokens in remote URLs), and git
// refuses to run when it cannot read that config.
func isGitWorktree(root string) bool {
	info, err := os.Lstat(filepath.Join(root, ".git"))
	return err == nil && info.Mode().IsRegular()
}

func hasEnv(env []string, key string) bool {
	for _, kv := range env {
		if strings.HasPrefix(kv, key+"=") {
			return true
		}
	}
	return false
}

var checkSystemReadPaths = []string{"/System", "/usr", "/bin", "/sbin", "/opt/homebrew", "/Library/Developer", "/Applications/Xcode.app", "/private/var/db/timezone", "/private/etc/localtime", "/private/etc/hosts", "/private/etc/passwd", "/private/etc/group", "/dev/null", "/dev/random", "/dev/urandom"}

// jobsCheckToolPaths pins installed tool roots in profile tests without changing loop checks.
var jobsCheckToolPaths = checkToolPaths

// jobsSandboxProfile wraps the authenticated engine as well as its commands.
// Unlike checks, it needs outbound network for the model API in every mode.
type jobsSandboxOptions struct {
	State   bool
	Browser string
}

func jobsSandboxProfile(home, worktree, result, scratch, codexHome, bin, engine, ptln string, options jobsSandboxOptions) (string, error) {
	paths := []*string{&home, &worktree, &result, &scratch, &codexHome, &bin, &engine, &ptln}
	for _, path := range paths {
		resolved, err := resolvedCheckPath(*path)
		if err != nil {
			return "", err
		}
		*path = resolved
	}
	// Worktrees live under Partyline state, but must never grant its parent.
	for _, path := range []string{worktree, result, scratch, codexHome, bin} {
		if path == "/" || insideCheckPath(home, path) {
			return "", fmt.Errorf("unsafe job sandbox root")
		}
	}
	runDir := filepath.Dir(scratch)
	if filepath.Base(scratch) != "scratch" || codexHome != filepath.Join(scratch, "codex-home") ||
		bin != filepath.Join(runDir, "bin") || result != filepath.Join(runDir, "result") ||
		insideCheckPath(runDir, worktree) || insideCheckPath(worktree, runDir) {
		return "", fmt.Errorf("job sandbox roots overlap run metadata")
	}
	if !safeCheckToolRoot(engine, home) || !safeCheckToolRoot(ptln, home) {
		return "", fmt.Errorf("unsafe job executable")
	}
	var p strings.Builder
	p.WriteString("(version 1)(allow default)(deny network*)(allow network-outbound (remote ip))(deny mach-lookup)(deny process-info*)(deny sysctl-read)(deny signal)(allow signal (target same-sandbox))(allow process-info* (target self))(deny system-fcntl (fcntl-command 80 110))")
	// Runtimes need CPU and OS information; process argv/environment remain denied.
	p.WriteString(`(allow sysctl-read (sysctl-name-regex #"^hw\." #"^kern\.os"))`)
	// Node 26 imports node:os at startup; both exact names are required to
	// prevent its uv_os_gethostname/uv_os_uname initialization from aborting.
	p.WriteString(`(allow sysctl-read (sysctl-name "kern.hostname" "kern.version"))`)
	// Codex synchronizes managed config for this domain. Explicit denies are
	// needed because the profile starts from allow default; other domains stay closed.
	p.WriteString(`(deny user-preference-read)(deny user-preference-write)(allow user-preference-read (preference-domain "com.openai.codex"))`)
	// CFPreferences uses these services and read-only shared memory for managed config.
	p.WriteString(`(allow mach-lookup (global-name "com.apple.cfprefsd.daemon") (global-name "com.apple.cfprefsd.agent") (local-name "com.apple.cfprefsd.agent"))`)
	p.WriteString(`(allow ipc-posix-shm-read* (ipc-posix-name-prefix "apple.cfprefs."))`)
	// DNS resolution uses the canonical socket path; the /var/run alias does not match.
	p.WriteString(`(allow network-outbound (remote unix-socket (path-literal "/private/var/run/mDNSResponder")))`)
	// TLS trust evaluation needs this four-service set from the proven Codex run.
	p.WriteString(`(allow mach-lookup (global-name "com.apple.trustd") (global-name "com.apple.trustd.agent") (global-name "com.apple.SecurityServer") (global-name "com.apple.TrustEvaluationAgent"))`)
	// Retain the standalone trustd.agent rule present in that same proven profile.
	p.WriteString(`(allow mach-lookup (global-name "com.apple.trustd.agent"))`)
	p.WriteString(`(deny file-read*)(allow file-read-metadata)(allow file-read* (literal "/"))`)
	// Public TLS configuration and CA bundle needed by the model API client.
	p.WriteString(`(allow file-read* (literal "/private/etc/ssl/openssl.cnf") (literal "/private/etc/ssl/cert.pem"))`)
	reads := append([]string(nil), checkSystemReadPaths...)
	reads = append(reads, jobsCheckToolPaths(home)...)
	roots, err := jobsCodexReadRoots(engine, home)
	if err != nil {
		return "", err
	}
	reads = append(reads, roots...)
	if options.Browser != "" {
		browser, err := resolvedCheckPath(options.Browser)
		if err != nil {
			return "", err
		}
		if bundle, _, ok := strings.Cut(browser, ".app/Contents/"); ok {
			browser = bundle + ".app"
		}
		if !safeCheckToolRoot(browser, home) {
			return "", fmt.Errorf("unsafe job browser installation")
		}
		reads = append(reads, browser)
	}
	reads = append(reads, ptln, bin, worktree, result, scratch, codexHome)
	for _, path := range reads {
		fmt.Fprintf(&p, "(allow file-read* (subpath %s))", strconv.Quote(path))
	}
	p.WriteString("(deny file-write*)")
	for _, path := range []string{worktree, result, scratch, codexHome} {
		fmt.Fprintf(&p, "(allow file-write* (subpath %s))", strconv.Quote(path))
	}
	p.WriteString(`(allow file-write* (literal "/dev/null"))`)
	fmt.Fprintf(&p, "(deny file-write* (subpath %s))", strconv.Quote(filepath.Join(worktree, ".git")))
	if options.State {
		fmt.Fprintf(&p, "(deny file-write* (subpath %s))", strconv.Quote(filepath.Join(worktree, ".job-state")))
	}
	return p.String(), nil
}

// Codex 0.172's bin/codex.js resolves an optional platform package via
// require.resolve, falling back to its own vendor/. npm may nest that package
// under codex/node_modules or hoist it beside codex. Resolve and validate the
// selected package separately: never open the enclosing @openai/node_modules.
func jobsCodexReadRoots(engine, home string) ([]string, error) {
	root := engine
	if before, _, ok := strings.Cut(engine, "/node_modules/@openai/codex/"); ok {
		root = before + "/node_modules/@openai/codex"
	}
	if !safeCheckToolRoot(root, home) {
		return nil, fmt.Errorf("unsafe Codex installation")
	}
	roots := []string{root}
	if root == engine {
		return roots, nil
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		return roots, nil
	}
	name := "codex-darwin-" + arch
	for _, candidate := range []string{filepath.Join(root, "node_modules", "@openai", name), filepath.Join(filepath.Dir(root), name)} {
		if _, err := os.Stat(filepath.Join(candidate, "package.json")); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		resolved, err := resolvedCheckPath(candidate)
		if err != nil {
			return nil, err
		}
		if !safeCheckToolRoot(resolved, home) {
			return nil, fmt.Errorf("unsafe Codex platform package")
		}
		roots = append(roots, resolved)
		break
	}
	return roots, nil
}
