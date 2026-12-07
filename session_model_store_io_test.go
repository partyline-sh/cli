package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func quietNotices(t *testing.T) func() []string {
	t.Helper()
	old := showNotices
	showNotices = func(bool) (string, bool) { return "", false }
	t.Cleanup(func() { showNotices = old })
	return func() []string {
		var texts []string
		for _, f := range pendingNotices() {
			b, _ := os.ReadFile(f)
			texts = append(texts, strings.TrimSpace(string(b)))
		}
		return texts
	}
}

func TestPlaceholderRecordsFromAnEarlierBuildAreDropped(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	old := `{"new-claude-1":{"engine":"claude","model":"opus","at":"2026-01-01T00:00:00Z"},
	         "new-claude-1·kg":{"engine":"claude","model":"opus","at":"2026-01-01T00:00:00Z","taken":true},
	         "wt-spike-9":{"engine":"gemini","model":"m1","at":"2026-01-01T00:00:00Z"},
	         "ses_keep":{"engine":"opencode","model":"acme/secure-small","at":"2026-01-01T00:00:00Z","taken":true}}`
	if err := os.WriteFile(launchModelsPath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recordLaunchModel(Spec{Key: "ses_new", Argv: []string{"opencode"}, LaunchModel: testModel}); err != nil {
		t.Fatal(err)
	}
	m, damaged := loadLaunchModelsFile()
	if damaged || len(m) != 2 || m["ses_keep"].Model != "acme/secure-small" || m["ses_new"].Model != testModel {
		t.Fatalf("store = %+v damaged %v", m, damaged)
	}
}

func TestDamagedStoreIsSetAsideOnFirstReadAndSaid(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	queued := quietNotices(t)
	_ = recordLaunchModel(Spec{Key: "ses_1", Argv: []string{"opencode"}, LaunchModel: testModel})
	_ = recordLaunchModel(Spec{Key: "ses_2", Argv: []string{"opencode"}, LaunchModel: "acme/secure-small"})
	whole, _ := os.ReadFile(launchModelsPath())
	cut := whole[:len(whole)/2]
	if err := os.WriteFile(launchModelsPath(), cut, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := recordedLaunchModel(aiSession{Tool: "opencode", ID: "ses_1"}); got != "" {
		t.Errorf("a damaged store gave a model: %q", got)
	}
	aside, _ := filepath.Glob(launchModelsPath() + ".corrupt-*")
	if len(aside) != 1 {
		t.Fatalf("after the first read, files set aside: %v", aside)
	}
	if kept, _ := os.ReadFile(aside[0]); string(kept) != string(cut) {
		t.Errorf("the file set aside is not the damaged one")
	}
	if _, err := os.Stat(launchModelsPath()); !os.IsNotExist(err) {
		t.Errorf("the damaged file is still in place: %v", err)
	}
	want := "model records were unreadable and were set aside as " + aside[0] +
		"; sessions reopened from the picker start on their engine's default until relaunched with --model"
	if got := queued(); len(got) != 1 || got[0] != want {
		t.Fatalf("notices = %q, want one: %q", got, want)
	}
	// later reads and writes: nothing more is set aside, nothing more is said
	_ = launchModelOf("ses_2")
	if err := recordLaunchModel(Spec{Key: "ses_3", Argv: []string{"opencode"}, LaunchModel: testModel}); err != nil {
		t.Fatal(err)
	}
	if again, _ := filepath.Glob(launchModelsPath() + ".corrupt-*"); len(again) != 1 || len(queued()) != 1 {
		t.Errorf("set aside %v, notices %q", again, queued())
	}
	m, damaged := loadLaunchModelsFile()
	if damaged || len(m) != 1 || m["ses_3"].Model != testModel {
		t.Fatalf("store after the write = %+v damaged %v", m, damaged)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(launchModelsPath()), ".jobs-*")); len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}

func TestStoreWriteErrorReachesTheCaller(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.Mkdir(launchModelsPath(), 0o700); err != nil { // the store's path cannot be replaced by a file
		t.Fatal(err)
	}
	sp := Spec{Key: "ses_1", Argv: []string{"opencode"}, LaunchModel: testModel}
	if err := recordLaunchModel(sp); err == nil {
		t.Error("recordLaunchModel hid a failed write")
	}
	if err := setLaunchModel("ses_1", sp); err == nil {
		t.Error("setLaunchModel hid a failed write")
	}
	if err := clearLaunchModel("ses_1"); err != nil {
		t.Errorf("clearing a record that is not there wrote something: %v", err)
	}
}

func TestConcurrentStoreWritersInOneProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = setLaunchModel(fmt.Sprintf("ses_%02d", i), Spec{Argv: []string{"opencode"}, LaunchModel: testModel})
		}()
	}
	wg.Wait()
	if m, damaged := loadLaunchModelsFile(); damaged || len(m) != 24 {
		t.Fatalf("%d of 24 records survived (damaged %v)", len(m), damaged)
	}
}

func TestConcurrentStoreWriterProcesses(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	const procs, each = 8, 10
	cmds := make([]*exec.Cmd, procs)
	for p := range cmds {
		cmds[p] = exec.Command(exe, "-test.run=^TestStoreWriterHelper$")
		cmds[p].Env = append(os.Environ(), "HOME="+home, fmt.Sprintf("PTLN_STORE_WRITER=p%d", p), fmt.Sprintf("PTLN_STORE_WRITES=%d", each))
	}
	for _, c := range cmds {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatalf("a writer process failed: %v", err)
		}
	}
	m, damaged := loadLaunchModelsFile()
	if damaged || len(m) != procs*each {
		t.Fatalf("%d of %d records survived (damaged %v)", len(m), procs*each, damaged)
	}
	var onDisk map[string]json.RawMessage
	b, _ := os.ReadFile(launchModelsPath())
	if json.Unmarshal(b, &onDisk) != nil {
		t.Fatalf("store is not valid JSON: %s", b)
	}
}

func TestStoreWriterHelper(t *testing.T) {
	prefix := os.Getenv("PTLN_STORE_WRITER")
	if prefix == "" {
		return
	}
	n, _ := strconv.Atoi(os.Getenv("PTLN_STORE_WRITES"))
	for i := 0; i < n; i++ {
		if err := setLaunchModel(fmt.Sprintf("ses_%s_%02d", prefix, i), Spec{Argv: []string{"opencode"}, LaunchModel: testModel}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(0)
}
