package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The docker wrapper: ~/.partyline/bin/docker (and docker-compose) is first on PATH in every
// Partyline agent pane (tmuxIdentityEnv). It runs the next docker on PATH after itself with the
// same arguments, plus: `docker run` and `docker create` get --label sh.partyline.session=<id>;
// `docker compose up|run|create` (compose has no flag to label containers) appends one line to
// ~/.partyline/processes/compose.jsonl naming the session, the project folder and the time. Every
// other command passes through untouched. Loop contractors do not get it: the loop cleans up theirs.

const (
	dockerSessionLabel = "sh.partyline.session"
	composeWindow      = 5 * time.Minute // a compose container belongs to the line written up to this long before it
)

func procBinDir() string     { return filepath.Join(stateDir(), "bin") }
func composeLogPath() string { return filepath.Join(procDir(), "compose.jsonl") }

// dockerWrapperPath is PATH with the wrapper's folder first, once.
func dockerWrapperPath(path string) string {
	bin, keep := procBinDir(), []string{procBinDir()}
	for _, dir := range filepath.SplitList(path) {
		if dir != "" && dir != bin {
			keep = append(keep, dir)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

// composeLine is one compose start a session ran.
type composeLine struct {
	Session string    `json:"session"`
	Folder  string    `json:"folder"`
	Project string    `json:"project,omitempty"`
	At      time.Time `json:"at"`
}

// dockerGlobalValue are docker's own flags that take a value, before the command.
var dockerGlobalValue = map[string]bool{"--config": true, "-c": true, "--context": true, "-H": true, "--host": true, "-l": true, "--log-level": true, "--tlscacert": true, "--tlscert": true, "--tlskey": true}

// composeValue are compose's flags that take a value, before its command.
var composeValue = map[string]bool{"-f": true, "--file": true, "-p": true, "--project-name": true, "--project-directory": true, "--env-file": true, "--profile": true, "--ansi": true, "--progress": true, "--parallel": true}

// commandAt is the index of the first argument that is not a flag (or a flag's value).
func commandAt(args []string, valued map[string]bool) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		if valued[a] {
			i++
		}
	}
	return len(args)
}

// dockerWrapArgs is what the real docker is given, and the compose start to record (nil for none).
func dockerWrapArgs(tool string, args []string, session, cwd string, now time.Time) ([]string, *composeLine) {
	if session == "" {
		return args, nil
	}
	compose := args
	if tool == "docker" {
		i := commandAt(args, dockerGlobalValue)
		if i >= len(args) {
			return args, nil
		}
		sub, at := args[i], i+1
		if sub == "container" && at < len(args) {
			sub, at = args[at], at+1
		}
		if sub == "run" || sub == "create" {
			out := append(append(append([]string{}, args[:at]...), "--label", dockerSessionLabel+"="+session), args[at:]...)
			return out, nil
		}
		if sub != "compose" {
			return args, nil
		}
		compose = args[i+1:]
	}
	i := commandAt(compose, composeValue)
	if i >= len(compose) || (compose[i] != "up" && compose[i] != "run" && compose[i] != "create") {
		return args, nil
	}
	return args, composeStart(compose[:i], session, cwd, now)
}

// composeStart is the line for a compose start: the --project-directory, else the folder of the
// first -f, else the current folder; the project name when one is given.
func composeStart(flags []string, session, cwd string, now time.Time) *composeLine {
	line := &composeLine{Session: session, Folder: cwd, At: now.UTC()}
	dir, file := "", ""
	for i := 0; i < len(flags); i++ {
		name, value, eq := strings.Cut(flags[i], "=")
		if !eq && composeValue[name] && i+1 < len(flags) {
			value = flags[i+1]
			i++
		}
		switch name {
		case "--project-directory":
			dir = value
		case "-f", "--file":
			if file == "" {
				file = value
			}
		case "-p", "--project-name":
			line.Project = value
		}
	}
	switch {
	case dir != "":
		line.Folder = absFrom(cwd, dir)
	case file != "":
		line.Folder = filepath.Dir(absFrom(cwd, file))
	}
	return line
}

func absFrom(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

// realDockerPath is the next tool on PATH after the wrapper's folder.
func realDockerPath(tool string) (string, bool) {
	wrapper := procBinDir()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || sameDir(dir, wrapper) {
			continue
		}
		p := filepath.Join(dir, tool)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// dockerExec replaces this process with the real tool; a variable so tests run it as a child.
var dockerExec = func(path string, args []string) error {
	return syscall.Exec(path, append([]string{path}, args...), os.Environ())
}

// dockerWrapMain is `ptln _docker-wrap <docker|docker-compose> <args…>`, run by the wrapper scripts.
func dockerWrapMain(argv []string) int {
	if len(argv) == 0 || (argv[0] != "docker" && argv[0] != "docker-compose") {
		fmt.Fprintln(os.Stderr, "usage: ptln _docker-wrap docker|docker-compose <args>")
		return 2
	}
	tool, args := argv[0], argv[1:]
	real, ok := realDockerPath(tool)
	if !ok {
		fmt.Fprintf(os.Stderr, "%s: command not found\n", tool)
		return 127
	}
	session := strings.TrimSpace(os.Getenv("PARTYLINE_SESSION_KEY"))
	if pane := strings.TrimSpace(os.Getenv("TMUX_PANE")); session == "" && pane != "" && os.Getenv("PARTYLINE") == "1" {
		session = "pane:" + pane
	}
	cwd, _ := os.Getwd()
	args, line := dockerWrapArgs(tool, args, session, cwd, time.Now())
	if line != nil {
		_ = appendComposeLine(*line) // never in the way of the command itself
	}
	if err := dockerExec(real, args); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "%s: %v\n", tool, err)
		return 126
	}
	return 0
}

func appendComposeLine(line composeLine) error {
	if err := os.MkdirAll(procDir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(composeLogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(line)
	_, err = f.Write(append(b, '\n'))
	return err
}
