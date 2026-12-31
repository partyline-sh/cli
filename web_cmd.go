package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// `ptln web`: the web page (web_server.go). Bare, it opens the page in the browser with a fresh
// sign-in link; `status` says where it is and who serves it; `logout` signs every browser out.

const webUsage = "usage: ptln web [--print | --no-open] [--board] [--port N]\n       ptln web status\n       ptln web logout"

func webMain(args []string) {
	if len(args) == 1 && (args[0] == "status" || args[0] == "logout") {
		var err error
		if args[0] == "status" {
			webStatus(os.Stdout)
		} else {
			err = webLogout(os.Stdout)
		}
		if err != nil {
			fatal(err)
		}
		return
	}
	req := webRequest{overview: true, label: "Web page", open: true, noteWriter: os.Stderr}
	port := 0
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch name {
		case "--print", "--no-open":
			req.open, req.bare = false, true
		case "--board":
			req.board = true
		case "--port":
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil {
				fatal(fmt.Errorf("--port needs a number\n%s", webUsage))
			}
			port = n
		default:
			fatal(fmt.Errorf("unknown argument %q\n%s", args[i], webUsage))
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if port != 0 {
		if err := webSetPort(port); err != nil {
			fatal(err)
		}
		fmt.Fprintf(os.Stderr, "web_port is now %d.\n", port)
		// A page served on another port moves within seconds (web_server.go: webWatch).
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if live, ok := liveLocalPage(); !ok || live == strconv.Itoa(port) {
				break
			}
		}
	}
	if err := webServe(ctx, os.Stdout, req); err != nil {
		fatal(err)
	}
}

// webStatus prints the address, whether it is served, by whom, and a port another program holds.
func webStatus(out io.Writer) {
	wanted, kept := webPortWanted()
	from := "the default; kept as web_port in " + settingsPath() + " once the page first runs"
	if kept {
		from = "web_port in " + settingsPath()
	}
	port, live := liveLocalPage()
	rec, _ := readLocalPageRecord()
	if !live {
		fmt.Fprintf(out, "Web page: http://127.0.0.1:%d/\n", wanted)
		if webPortAnswers(wanted) {
			fmt.Fprintf(out, "Running: no. %s\n", (&webPortTaken{wanted}).Error())
		} else {
			fmt.Fprintln(out, "Running: no. The background watcher serves it while Partyline runs; `ptln web` starts it.")
		}
		fmt.Fprintf(out, "Port: %d, %s\n", wanted, from)
		return
	}
	fmt.Fprintf(out, "Web page: http://127.0.0.1:%s/\n", port)
	switch rec.By {
	case webByWatcher:
		fmt.Fprintf(out, "Running: yes, served by Partyline's background watcher (pid %d), for as long as Partyline runs\n", rec.PID)
	case webByCommand:
		fmt.Fprintf(out, "Running: yes, served by a `ptln web` command in the foreground (pid %d); the watcher takes over when Partyline runs and that command ends\n", rec.PID)
	default:
		fmt.Fprintf(out, "Running: yes, served by process %d\n", rec.PID)
	}
	fmt.Fprintf(out, "Port: %s, %s\n", port, from)
	if strconv.Itoa(wanted) != port {
		fmt.Fprintf(out, "Moving to port %d (web_port) within seconds.\n", wanted)
	}
	fmt.Fprintln(out, "Sign in: `ptln web` opens a one-time link; a browser stays signed in for 30 days from the sign-in. `ptln web logout` signs every browser out.")
}

// webLogout replaces the machine's web secret: every browser's cookie stops working, and so does
// every sign-in link not yet opened.
func webLogout(out io.Writer) error {
	if err := rotateWebSecret(); err != nil {
		return err
	}
	fmt.Fprintln(out, "Signed out: every browser must sign in again, with `ptln web`. Sign-in links not yet opened no longer work.")
	return nil
}
