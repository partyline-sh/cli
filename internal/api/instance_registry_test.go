package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The regression these tests exist for: an instance that changes address used to orphan every
// machine enrolled with it. Credentials lived under envs/<host>/, so a new hostname meant a new,
// empty directory — no token, no device enrolment, and daemons retrying an endpoint that had
// stopped listening. Each test below names the property that has to hold instead.

func TestConfigDirFallsBackToHostWhenNothingIsKnown(t *testing.T) {
	withHome(t)
	t.Setenv("PARTYLINE_API", "https://ptln.example.com")

	got := ConfigDir()
	want := filepath.Join(os.Getenv("HOME"), ".partyline", "envs", "ptln.example.com")
	if got != want {
		t.Fatalf("unprobed host should keep the historical directory\n got %s\nwant %s", got, want)
	}
}

// A hand-edited or corrupted registry must not be able to walk out of the config tree.
func TestRegistryCannotEscapeTheConfigTree(t *testing.T) {
	home := withHome(t)
	t.Setenv("PARTYLINE_API", "https://ptln.example.com")

	reg := instanceRegistry{
		Instances: map[string]InstanceRecord{"x": {Dir: "../../../../etc"}},
		Hosts:     map[string]string{"ptln.example.com": "x"},
	}
	b, _ := json.MarshalIndent(reg, "", "  ")
	if err := os.MkdirAll(filepath.Join(home, ".partyline"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".partyline", "instances.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	got := ConfigDir()
	if !filepath.HasPrefix(got, filepath.Join(home, ".partyline", "envs")) {
		t.Fatalf("config dir escaped the envs tree: %s", got)
	}
}

func TestCorruptRegistryFallsBackToHostname(t *testing.T) {
	home := withHome(t)
	t.Setenv("PARTYLINE_API", "https://ptln.example.com")
	if err := os.MkdirAll(filepath.Join(home, ".partyline"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".partyline", "instances.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(home, ".partyline", "envs", "ptln.example.com")
	if got := ConfigDir(); got != want {
		t.Fatalf("an unreadable registry must degrade to the historical layout\n got %s\nwant %s", got, want)
	}
}

// Production's layout is load-bearing for machines that logged in when there was a hosted service:
// its files are at the root, not under envs/.
func TestProductionLayoutIsUntouched(t *testing.T) {
	home := withHome(t)
	t.Setenv("PARTYLINE_API", prodBase)
	if got := ConfigDir(); got != filepath.Join(home, ".partyline") {
		t.Fatalf("production must keep ~/.partyline; got %s", got)
	}
}
