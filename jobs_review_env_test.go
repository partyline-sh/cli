package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestJobsReviewHermeticSecretsPreservesGitConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.partyline-builders-do-not-push://.pushInsteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://")
	t.Setenv("API_KEY", "fixture-secret")
	old := jobsTestHostEnv
	t.Cleanup(func() { jobsTestHostEnv = old })
	jobsTestHostEnv = os.Environ()
	jobsTestHermeticSecrets(t)
	if os.Getenv("API_KEY") != "" {
		t.Fatal("inherited credential was retained")
	}
	out, err := exec.Command("git", "config", "--get", "url.partyline-builders-do-not-push://.pushInsteadOf").CombinedOutput()
	if err != nil || string(out) != "https://\n" {
		t.Fatalf("inherited push restriction changed: %q, %v", out, err)
	}
}
