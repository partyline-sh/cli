package main

import (
	"io"
	"reflect"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func testPhoneAccessCreation(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-creation")
	store, route := remoteInputFixture(t)
	if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
		t.Fatal(err)
	}
	saved := aiSession{Tool: "gemini", ID: "saved", Title: "saved", Cwd: t.TempDir(), resumeArgv: standInEngine(t, "gemini")}
	saved.resumeDir = saved.Cwd
	saveLauncherCache([]aiSession{saved})
	before := launcherSpec(saved, loadLLMMeta())
	req := remote.Message{Type: "session_open", ID: "closed-off", Data: map[string]string{"key": "saved", "engine": "gemini"}}
	if result := store.handle(route, req, time.Now()); result.Status != "refused" || result.Data != nil {
		t.Fatal(result)
	}
	if remoteRequire("gemini:saved", "test") == nil {
		t.Fatal("closed saved session included automatically")
	}
	chooseRemoteAccess(t, "gemini:saved")
	if after := launcherSpec(saved, loadLLMMeta()); !reflect.DeepEqual(before, after) {
		t.Fatal("phone settings changed local launch", before, after)
	}
	req.ID = "open-on"
	opened := store.handle(route, req, time.Now())
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	pane := opened.Data.(map[string]string)["pane"]
	tagTmuxPane(pane, Spec{Key: "saved", Engine: "gemini", Argv: []string{"/bin/sh"}})
	if err := remoteAccess([]string{"off", "gemini:saved"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	req.ID = "open-pane-off"
	if result := store.handle(route, req, time.Now()); result.Status != "refused" || result.Data != nil {
		t.Fatal("open pane bypass", result)
	}
	// Even a cached open result is inaccessible once the session is off.
	req.ID = "open-on"
	if result := store.handle(route, req, time.Now()); result.Status != "refused" || result.Data != nil {
		t.Fatal("cached bypass", result)
	}
	chooseRemoteAccess(t, "gemini:other")
	mixed := req
	mixed.Data = map[string]string{"engine": "gemini", "key": "other"}
	if result := store.handle(route, mixed, time.Now()); result.Status != "refused" || result.Data != nil {
		t.Fatal("cached result escaped its original rule", result)
	}
	if err := tmuxCmd("kill-pane", "-t", pane).Run(); err != nil {
		t.Fatal(err)
	}
	req.ID = "closed-again-off"
	if result := store.handle(route, req, time.Now()); result.Status != "refused" {
		t.Fatal(result)
	}
	if r := store.handle(route, remote.Message{Type: "shell_open", ID: "shell-off"}, time.Now()); r.Status != "refused" {
		t.Fatal(r)
	}
	chooseRemoteAccess(t, "terminal:new")
	shell := store.handle(route, remote.Message{Type: "shell_open", ID: "new-shell"}, time.Now())
	if shell.Status != "ok" {
		t.Fatal(shell)
	}
	shellPane := shell.Data.(map[string]string)["pane"]
	if err := remotePaneAccess(shellPane); err != nil {
		t.Fatal("new shell not included", err)
	}
	if remoteRequire("gemini:saved", "test") == nil {
		t.Fatal("new shell included old conversation")
	}
	id := remotePaneID(shellPane)
	if err := remoteAccess([]string{"off", id}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if result := store.handle(route, remote.Message{Type: "shell_open", ID: "new-shell"}, time.Now()); result.Status != "refused" || result.Data != nil {
		t.Fatal("cached creation bypassed shell grant", result)
	}
	// No data boundary file or remote setting changes the stand-in's argv.
	if after := launcherSpec(saved, loadLLMMeta()); !reflect.DeepEqual(before, after) {
		t.Fatal("local launch changed", before, after)
	}
}
