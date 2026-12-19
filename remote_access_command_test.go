package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// A shell the phone drives, or an agent in an included pane, must not be able to widen access
// by running the command: on and off refuse from inside a pane the phone can use.
func TestRemoteAccessRefusesFromAPhonePane(t *testing.T) {
	tmuxTestServer(t, "ptln-command-self-grant")
	pane := openTagged(t, Spec{Key: "terminal:mine", Argv: []string{"bash"}})
	other := openTagged(t, Spec{Engine: "codex", Key: "elsewhere", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "terminal:mine")
	ancestor := chatAncestorPane
	t.Cleanup(func() { chatAncestorPane = ancestor })
	chatAncestorPane = func() string { return pane }
	for _, args := range [][]string{{"on", "codex:elsewhere"}, {"off", "terminal:mine"}, {"on", "terminal:new"}} {
		err := remoteAccess(args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "running inside a pane the phone can use") || !strings.Contains(err.Error(), "ptln remote access") {
			t.Fatal(args, err)
		}
	}
	if err := remoteExclusion([]string{"exclude", "terminal:mine"}, io.Discard); err == nil {
		t.Fatal("the alias bypassed the refusal")
	}
	if s, _ := loadSettings(); !slices.Equal(s.RemoteIncluded, []string{"terminal:mine"}) {
		t.Fatal("a refused command changed access", s.RemoteIncluded)
	}
	// Listing is still allowed there, and a pane that is not included can change access.
	if err := remoteAccess(nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	chatAncestorPane = func() string { return other }
	if err := remoteAccess([]string{"on", "codex:elsewhere"}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteAccessShellWarningAndOwnScreens(t *testing.T) {
	tmuxTestServer(t, "ptln-command-shell-warning")
	var out bytes.Buffer
	for _, id := range []string{"terminal:new", "phone:new", "codex:plain", "chat"} {
		out.Reset()
		if err := remoteAccess([]string{"on", id}, &out); err != nil {
			t.Fatal(err)
		}
		want := "Phone access on for " + id + ".\n"
		if remoteShellGrant(id) {
			want += remoteShellWarning
		}
		if out.String() != want {
			t.Fatalf("%s: %q", id, out.String())
		}
	}
	if strings.Count(remoteShellWarning, ".") != 1 || !strings.Contains(remoteShellWarning, "everything this computer account can") || !strings.Contains(remoteShellWarning, "every paired phone") {
		t.Fatal(remoteShellWarning)
	}
	// A pane showing one of Partyline's own screens is not a terminal to include.
	// This test binary under the name ptln, sleeping: tmux reports a pane's program by the name
	// it was started under, and no other program can be given that name on every system.
	self := filepath.Join(t.TempDir(), "ptln")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Link(exe, self) != nil {
		program, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(self, program, 0700); err != nil {
			t.Fatal(err)
		}
	}
	screen := openTagged(t, Spec{Argv: []string{"sleep", "60"}})
	if b, err := tmuxCmd("set-option", "-p", "-u", "-t", screen, "@ptln_spec").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	if b, err := tmuxCmd("respawn-pane", "-k", "-t", screen, "env", "PTLN_TEST_STAND_IN_SLEEP=1", self, "-test.run", "^TestStandInSleep$").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if name, _ := tmuxCmd("display-message", "-p", "-t", screen, "#{pane_current_command}").Output(); strings.TrimSpace(string(name)) == "ptln" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture: the pane is not running a program named ptln")
		}
		time.Sleep(20 * time.Millisecond)
	}
	err = remoteAccess([]string{"on", "terminal:" + screen}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Partyline's own screens") || !strings.Contains(err.Error(), "use the chat or loops switch") {
		t.Fatal(err)
	}
	out.Reset()
	if err := remoteAccess(nil, &out); err != nil || !strings.Contains(out.String(), "off\tPartyline screen (use the chat or loops switch)\t") {
		t.Fatal(out.String(), err)
	}
}

// A shell's grant ends with its shell: closed from the phone it is removed at once, and one
// that ended any other way is dropped the next time the list is read on the computer.
func TestRemoteShellGrantEndsWithItsShell(t *testing.T) {
	tmuxTestServer(t, "ptln-command-shell-lifetime")
	store, phone := remoteInputFixture(t)
	chooseRemoteAccess(t, "terminal:new")
	keep := openTagged(t, Spec{Engine: "codex", Key: "keep", Argv: []string{"sleep", "60"}})
	now := time.Now()
	grants := func() (ids []string) {
		s, _ := loadSettings()
		for _, id := range s.RemoteIncluded {
			if strings.HasPrefix(id, "terminal:") && id != "terminal:new" {
				ids = append(ids, id)
			}
		}
		return ids
	}
	open := func(id string) string {
		r := store.handle(phone, remote.Message{Type: "shell_open", ID: id}, now)
		if r.Status != "ok" {
			t.Fatal(r)
		}
		return r.Data.(map[string]string)["pane"]
	}
	first, second := open("first"), open("second")
	if len(grants()) != 2 {
		t.Fatal(grants())
	}
	target := ""
	for _, row := range remoteSessionInventory() {
		if row["pane"] == first {
			target = row["terminalTarget"]
		}
	}
	if r := store.handle(phone, remote.Message{Type: "terminal_close", ID: "close", Pane: first, Target: target}, now); r.Status != "ok" {
		t.Fatal(r)
	}
	if got := grants(); len(got) != 1 || got[0] != remotePaneID(second) {
		t.Fatal("closing a shell kept its grant", got)
	}
	// The second shell ends on its own (its program exits, or the person closes the tab).
	if err := tmuxCmd("kill-pane", "-t", second).Run(); err != nil {
		t.Fatal(err)
	}
	if err := remoteAccess(nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := grants(); len(got) != 0 {
		t.Fatal("a grant outlived its shell", got)
	}
	_ = keep
}

// Turning access off must not depend on the rest of the settings file being valid.
func TestRemoteAccessOffIgnoresUnrelatedInvalidSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-command-invalid-unused")
	if err := os.MkdirAll(stateDir(), 0700); err != nil {
		t.Fatal(err)
	}
	// A builder that names no known engine fails validation; so would a missing quality file.
	original := `{"builder":["no-such-engine:acme/secure-large"],"remote_included":["chat","codex:shared"],"ask_me":true}` + "\n"
	if err := os.WriteFile(settingsPath(), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings()
	if err != nil || writeSettings(s) == nil {
		t.Fatal("fixture: the settings file should load and fail validation", err)
	}
	for _, args := range [][]string{{"off", "codex:shared"}, {"on", "codex:other"}} {
		if err := remoteAccess(args, io.Discard); err != nil {
			t.Fatal(args, err)
		}
	}
	var file map[string]json.RawMessage
	b, _ := os.ReadFile(settingsPath())
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	list := func(key string) (ids []string) { _ = json.Unmarshal(file[key], &ids); return ids }
	if !slices.Equal(list("remote_included"), []string{"chat", "codex:other"}) || len(list("remote_excluded")) != 0 || !slices.Equal(list("builder"), []string{"no-such-engine:acme/secure-large"}) || string(file["ask_me"]) != "true" {
		t.Fatal(string(b))
	}
}

// A tab an older Partyline tagged on its window has no pane record. Turning the conversation on
// records the pane when it is alone in its tab; with a neighbour nothing is recorded, the person
// is told to reopen it, and the phone is not handed the pane as open.
func TestRemoteAccessAdoptsAWindowTaggedConversation(t *testing.T) {
	tmuxTestServer(t, "ptln-command-adopt")
	store, phone := remoteInputFixture(t)
	legacy := func(key string) string {
		sp := Spec{Engine: "codex", Key: key, Argv: []string{"sleep", "60"}}
		pane := openTagged(t, sp)
		raw, _ := json.Marshal(sp)
		for option, value := range map[string]string{"@ptln_key": key, "@ptln_spec": base64.StdEncoding.EncodeToString(raw)} {
			if err := tmuxCmd("set-option", "-w", "-t", windowOf(t, pane), option, value).Run(); err != nil {
				t.Fatal(err)
			}
			if err := tmuxCmd("set-option", "-p", "-u", "-t", pane, option).Run(); err != nil {
				t.Fatal(err)
			}
		}
		return pane
	}
	alone, crowded := legacy("alone"), legacy("crowded")
	splitPane(t, crowded)
	saveLauncherCache([]aiSession{{ID: "alone", Tool: "codex", resumeDir: t.TempDir(), resumeArgv: standInEngine(t, "gemini")}, {ID: "crowded", Tool: "codex", resumeDir: t.TempDir(), resumeArgv: standInEngine(t, "gemini")}})
	// Included before anything is recorded (an upgrade with the list already written).
	if err := updateRemoteInclusions(func(ids []string) []string { return append(ids, "codex:alone", "codex:crowded") }); err != nil {
		t.Fatal(err)
	}
	var listed bytes.Buffer
	if err := remoteAccess(nil, &listed); err != nil || !strings.Contains(listed.String(), "tagged by an older Partyline: turn it on to record it\tcodex:alone\n") || !strings.Contains(listed.String(), "tagged by an older Partyline: close and reopen it\tcodex:crowded\n") {
		t.Fatal(listed.String(), err)
	}
	if remotePaneAccess(alone) == nil {
		t.Fatal("a listing recorded the pane")
	}
	for id, pane := range map[string]string{"alone": alone, "crowded": crowded} {
		r := store.handle(phone, remote.Message{Type: "session_open", ID: "before-" + id, Data: map[string]string{"engine": "codex", "key": id}}, time.Now())
		if r.Status != "refused" || r.Data != nil || r.Reason != "session_open refused: no pane record; inspect with ptln remote access" {
			t.Fatal("the phone was handed a pane it cannot use", pane, r)
		}
	}
	var out bytes.Buffer
	if err := remoteAccess([]string{"on", "codex:alone"}, &out); err != nil || out.String() != "Recorded pane "+alone+" as codex:alone (an older Partyline had tagged only its tab).\nPhone access on for codex:alone.\n" {
		t.Fatal(out.String(), err)
	}
	if _, err := remoteScreenIdentity(alone); err != nil {
		t.Fatal(err)
	}
	if r := store.handle(phone, remote.Message{Type: "session_open", ID: "after", Data: map[string]string{"engine": "codex", "key": "alone"}}, time.Now()); r.Status != "ok" || r.Data.(map[string]string)["pane"] != alone {
		t.Fatal(r)
	}
	out.Reset()
	if err := remoteAccess([]string{"on", "codex:crowded"}, &out); err != nil || !strings.Contains(out.String(), "holds more than one pane. Close and reopen the session.\n") {
		t.Fatal(out.String(), err)
	}
	if _, err := remoteScreenIdentity(crowded); err == nil || !strings.Contains(err.Error(), "no pane record") {
		t.Fatal("a crowded tab was adopted", err)
	}
	if r := store.handle(phone, remote.Message{Type: "session_open", ID: "crowded-after", Data: map[string]string{"engine": "codex", "key": "crowded"}}, time.Now()); r.Status != "refused" || r.Data != nil {
		t.Fatal(r)
	}
}

// TestStandInSleep is the program behind a stand-in pane: it only sleeps, and only when asked.
func TestStandInSleep(t *testing.T) {
	if os.Getenv("PTLN_TEST_STAND_IN_SLEEP") != "" {
		time.Sleep(time.Minute)
	}
}
