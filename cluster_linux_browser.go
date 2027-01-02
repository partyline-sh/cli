package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Keep the tested Chromium namespace exceptions scoped to browser containers.
// An arbitrary worker-supplied seccomp profile could disable Docker's filter.
const clusterBrowserSeccompFile = "browser-seccomp.json"
const clusterBrowserSeccompSHA256 = "b38f147f4cfae160944001b73ab2790a85d1f00277ad510bbc03d51ad439f7ad"

func clusterBrowserDockerConfig(dir, profile string) (string, string, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || os.Getuid() == 0 {
		return "", "", errors.New("coordinated container browser requires a non-root Linux/amd64 worker")
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		return "", "", fmt.Errorf("read coordinated browser seccomp profile: %w", err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != clusterBrowserSeccompSHA256 {
		return "", "", errors.New("coordinated browser seccomp profile does not match the tested profile")
	}
	config, err := os.MkdirTemp(dir, ".browser-docker-")
	if err != nil {
		return "", "", err
	}
	local := filepath.Join(config, clusterBrowserSeccompFile)
	if err := os.WriteFile(local, data, 0600); err != nil {
		_ = os.RemoveAll(config)
		return "", "", err
	}
	return config, "--security-opt=seccomp=" + local, nil
}

// browserFixture has already set up the scratch directory and resolved the
// browser executable. Ask Chromium itself to confirm both sandbox layers.
const clusterBrowserSandboxCheck = `
"$b" --headless --allow-chrome-scheme-url --disable-gpu --disable-background-networking --no-first-run --user-data-dir="$profile/diagnostics" --dump-dom chrome://sandbox/ > "$profile/sandbox.html"
for feature in 'PID namespaces' 'Network namespaces' 'Seccomp-BPF sandbox'; do
    grep -Fq ">$feature</td><td class=\"good\">Yes</td>" "$profile/sandbox.html" || exit 1
done
grep -Fq '>Layer 1 Sandbox</td><td class="good">Namespace</td>' "$profile/sandbox.html"
echo PTLN_BROWSER_SANDBOX_VERIFIED
`
