package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// No test opens a browser, a terminal window or an app on the machine it runs on: open, xdg-open
// and osascript are stood in for on PATH, then every route that runs one is taken (D and w on All
// sessions, the browser the usage page and cards use, a session opened in a new Ghostty window),
// and none of them may have run.
func TestTestsNeverOpenAWindow(t *testing.T) {
	bin, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"open", "xdg-open", "osascript"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> " + ran + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	for _, v := range []*func(string){&launcherMenuBrowser, &usageOpen, &cardBrowser} {
		was := *v
		*v = openBrowser // the real one, whatever another test left there
		t.Cleanup(func() { *v = was })
	}

	all := screenFixtures(t)[screenAll].(launcherPopup)
	launcherPress(all, "D")
	launcherPress(all, "w")
	openBrowser("https://partyline.sh/docs")
	usageOpen("http://127.0.0.1:1/")
	cardBrowser("http://127.0.0.1:1/")
	t.Setenv("TMUX", "")
	t.Setenv("TERM_PROGRAM", "ghostty")
	if _, err := openInNewTab(aiSession{Tool: "claude", ID: "0123456789abcdef", resumeArgv: []string{"claude", "--resume", "0123456789abcdef"}, resumeDir: t.TempDir()}); err == nil {
		t.Error("a session was opened in a new window from a test")
	}
	// openBrowser starts its command without waiting: give a started one time to write.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(ran); err == nil {
			t.Fatalf("a test ran:\n%s", b)
		}
	}
}

// hostPrograms are the programs that reach past partyline on the machine (host_commands.go).
var hostProgramRun = regexp.MustCompile(`exec\.Command(Context)?\(\s*(ctx,\s*)?"(open|xdg-open|osascript|launchctl|systemctl|pkill)"`)

// signalSent is a signal sent to a process by its id (0, which only asks whether it is there, is
// not one).
var signalSent = regexp.MustCompile(`syscall\.Kill\([^)]*syscall\.SIG[A-Z]+\)`)

// ownChildren are the files that signal only processes they started themselves, by pid or process
// group (session_guard.go says which and why).
var ownChildren = []string{"contractor.go", "proctree.go", "jobs_runner.go", "card_viewer.go", "desktop_connect.go"}

// Every run of one of them goes through hostCommand, or sits in a function that returns first
// under a test (the tray, a separate binary), and every signal to a process this one did not start
// asks realSession: a new direct run or signal fails here.
func TestHostProgramsGoThroughTheGuard(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "cmd/*/*.go", "internal/*/*.go"} {
		found, _ := filepath.Glob(pattern)
		files = append(files, found...)
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || file == "host_commands.go" {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		// A signal to a process this one did not start is the login session's: only where
		// realSession allows it.
		for _, at := range signalSent.FindAllStringIndex(src, -1) {
			if slices.Contains(ownChildren, file) || strings.HasPrefix(file, "internal/phoneterm/") {
				continue
			}
			checked++
			start := strings.LastIndex(src[:at[0]], "\nfunc ")
			end := strings.Index(src[at[0]:], "\n}\n")
			if start < 0 || end < 0 || !strings.Contains(src[start:at[0]+end], "realSession()") {
				t.Errorf("%s:%d sends %q to a process it did not start without asking realSession (session_guard.go)", file, strings.Count(src[:at[0]], "\n")+1, src[at[0]:at[1]])
			}
		}
		for _, at := range hostProgramRun.FindAllStringIndex(src, -1) {
			checked++
			start := strings.LastIndex(src[:at[0]], "\nfunc ")
			end := strings.Index(src[at[0]:], "\n}\n")
			if start < 0 || end < 0 || !strings.Contains(src[start:at[0]+end], "testing.Testing()") {
				line := strings.Count(src[:at[0]], "\n") + 1
				t.Errorf("%s:%d runs %q directly: go through hostCommand (host_commands.go)", file, line, src[at[0]:at[1]])
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no run of a host program at all: the scan is looking in the wrong place")
	}
}

// launchctl, systemctl and pkill ask realSession first: refused from a home that is not the login
// home, whatever stand-in PATH holds; with realSession allowing it, the stand-in runs.
func TestHostCommandAsksTheLoginSession(t *testing.T) {
	bin, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "launchctl"), []byte("#!/bin/sh\necho launchctl \"$@\" >> "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	was := realSession
	t.Cleanup(func() { realSession = was })
	if err := hostCommand("launchctl", "bootout", "gui/1/x").Run(); err == nil || !strings.Contains(err.Error(), "not touched from tests") {
		t.Fatalf("under a test, with no stand-in for realSession: %v", err)
	}
	realSession = func() error { return sessionHomeCheck("/scratch/home", "/Users/someone") }
	if err := hostCommand("launchctl", "print", "gui/1/x").Run(); err == nil || !strings.Contains(err.Error(), "not your login home") {
		t.Fatalf("from another home: %v", err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("launchctl ran from another home")
	}
	realSession = func() error { return nil }
	if err := hostCommand("launchctl", "print", "gui/1/x").Run(); err != nil {
		t.Fatalf("the stand-in did not run: %v", err)
	}
	if b, _ := os.ReadFile(ran); !strings.Contains(string(b), "launchctl print gui/1/x") {
		t.Fatalf("ran: %q", b)
	}
}
