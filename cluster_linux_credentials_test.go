package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func TestClusterLinuxRequiresCredentialBroker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	n := clusterNode{home: home, dir: t.TempDir()}
	image := "fixture@sha256:" + strings.Repeat("0", 64)
	jobsTestOK(t, writeJobsJSON(filepath.Join(n.dir, "linux-image.json"), image))
	d := jobs.Definition{Job: jobsTestJob("credential-test")}
	d.Job.Capabilities = []jobs.Capability{jobs.CapNetwork, jobs.CapWriteWorktree}
	now := time.Now()
	n.linuxProbe = &clusterLinuxProbe{browserRuntime: image, browserChecked: now, browserReady: true}
	if n.linuxEligible(d, now) {
		t.Fatal("worker advertised an engine with no credential broker")
	}
	if err := clusterCheckLinuxEngine(n.dir, image, d); !errors.Is(err, errClusterLinuxCredentials) {
		t.Fatalf("expected credential broker refusal before probing Docker, got %v", err)
	}
	dir := t.TempDir()
	run := jobs.Run{JobID: "example.invalid/project#credential-test", ClusterTask: "fixture"}
	_, err := clusterIsolateLinux(home, dir, run, jobsLaunch{Engine: "codex", Repo: jobsTestRepo(t), ClusterImage: image}, nil, io.Discard)
	if !errors.Is(err, errClusterLinuxCredentials) {
		t.Fatalf("previously accepted launch reached container setup: %v", err)
	}
	entries, err := os.ReadDir(dir)
	jobsTestOK(t, err)
	if len(entries) != 0 {
		t.Fatalf("refused launch staged files: %v", entries)
	}
}

func TestClusterGitSnapshotUsesSourceObjectFormat(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			repo, snapshot := t.TempDir(), t.TempDir()
			git := func(args ...string) string {
				t.Helper()
				output, err := exec.Command("git", args...).CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %s: %v", args, output, err)
				}
				return strings.TrimSpace(string(output))
			}
			git("init", "--object-format="+format, repo)
			git("-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
			head := git("-C", repo, "rev-parse", "HEAD")
			jobsTestOK(t, clusterGitSnapshot(t.Context(), snapshot, repo, head))
			got := git("--git-dir="+filepath.Join(snapshot, "snapshot.git"), "rev-parse", "--show-object-format", "HEAD")
			if got != format+"\n"+head {
				t.Fatalf("snapshot uses unexpected format or commit: %s", got)
			}
		})
	}
}
