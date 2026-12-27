package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// The web page is always there while Partyline is: the background watcher (watcher.go) hosts it on
// its kept port (web_port.go) for as long as the watcher runs, with no idle shutdown, and the
// sign-in lasts across its restarts (web_login.go). `ptln web`, `ptln usage --web`, the ctrl-\ menu
// and the Loops board only mint a sign-in link for it. When no watcher can run (Partyline's tmux
// server is not up), the command serves the page itself in the foreground, as before.

const (
	webByWatcher = "watcher"
	webByCommand = "command"
)

// webStartWait is how long a command waits for a watcher it started to serve the page.
var webStartWait = 5 * time.Second

// errWebPageBusy: another page server of this person holds the page lock.
var errWebPageBusy = errors.New("another Partyline web page server is starting or running")

func webLockPath() string { return filepath.Join(usageDir(), "page.lock") }

// webLock takes the page lock for a server's whole life, so one runs at a time and only it
// chooses the port. The kernel drops it when the process ends, and exec (a watcher's update)
// closes it with the old image.
func webLock() (*os.File, error) {
	if err := os.MkdirAll(usageDir(), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(webLockPath(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()
		return nil, errWebPageBusy
	}
	return f, nil
}

// newWebPage is the page on the kept port, with the lasting sign-in and every route.
func newWebPage(by string) (*localPage, error) {
	lock, err := webLock()
	if err != nil {
		return nil, err
	}
	ln, _, err := webListen()
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	page, err := newLocalPageOn(ln, true)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	page.lock, page.by = lock, by
	usageRoutes(page)
	return page, nil
}

// webWatch is the watcher's page: served until ctx ends. A page a command already serves in the
// foreground is left alone, and taken over once that command ends.
func webWatch(ctx context.Context) {
	pause := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	for ctx.Err() == nil {
		if r, ok := readLocalPageRecord(); ok && r.PID != os.Getpid() {
			if _, live := liveLocalPage(); live {
				pause(10 * time.Second)
				continue
			}
		}
		page, err := newWebPage(webByWatcher)
		if err != nil {
			pause(10 * time.Second) // a held port is asked again, and a --port move is seen
			continue
		}
		page.stay = true
		forget, err := page.record()
		if err != nil {
			page.close()
			pause(30 * time.Second)
			continue
		}
		// Served until the watcher stops or `ptln web --port` keeps another port.
		moved, stop := context.WithCancel(ctx)
		go func() {
			for moved.Err() == nil {
				pause(5 * time.Second)
				if p, _ := webPortWanted(); strconv.Itoa(p) != page.port {
					stop()
				}
			}
		}()
		_ = page.serve(moved)
		stop()
		forget()
		pause(time.Second)
	}
}

// webLink is a one-time sign-in link for the server on port; board lands on the Loops board.
func webLink(port string, board bool) (string, error) {
	token, err := mintLocalPageToken()
	if err != nil {
		return "", err
	}
	link := "http://127.0.0.1:" + port + "/?token=" + token
	if board {
		link += "&to=board"
	}
	return link, nil
}

// webRequest is how a command shows the page: label names it on the printed line; bare prints the
// link alone, for a script; open hands it to the browser.
type webRequest struct {
	label      string
	open, bare bool
	overview   bool
	board      bool
	noteWriter io.Writer // where the line after the link goes when bare; nil drops it
}

// webServe opens the page from the server that runs, starting the watcher when it is not running,
// or serves it in the foreground when no watcher can run.
func webServe(ctx context.Context, out io.Writer, req webRequest) error {
	// A secret that cannot be used would let nobody in: say so before printing a link.
	if _, err := webSecret(); err != nil {
		return fmt.Errorf("the web page's sign-in secret cannot be used (%v); remove %s, then run `ptln web logout` and `ptln web` again", err, webSecretPath())
	}
	port, ok := liveLocalPage()
	if !ok && webStartWatcher() {
		port, ok = webWaitLive(ctx, webStartWait)
	}
	if !ok {
		if blocked := webPortBlocked(); blocked != 0 && webPortAnswers(blocked) {
			if p, _ := webPortWanted(); p == blocked {
				return &webPortTaken{blocked}
			}
		}
	}
	if ok {
		link, err := webLink(port, req.board)
		if err != nil {
			return err
		}
		webShow(out, req, link, fmt.Sprintf("Served by Partyline on this machine. The link signs a browser in once, within %s.", localPageTokenLife))
		return nil
	}
	page, err := newWebPage(webByCommand)
	if errors.Is(err, errWebPageBusy) {
		// Another server of ours is starting: use it once it answers.
		if port, ok = webWaitLive(ctx, webStartWait); ok {
			link, err := webLink(port, req.board)
			if err != nil {
				return err
			}
			webShow(out, req, link, fmt.Sprintf("Served by Partyline on this machine. The link signs a browser in once, within %s.", localPageTokenLife))
			return nil
		}
	}
	if err != nil {
		return err
	}
	forget, err := page.record()
	if err != nil {
		page.close()
		return err
	}
	defer forget()
	link, err := webLink(page.port, req.board)
	if err != nil {
		page.close()
		return err
	}
	webShow(out, req, link, fmt.Sprintf("Partyline is not running, so this command serves the page itself, from this machine only: until ctrl-c, or %s after you last use the page. The link signs a browser in once, within %s.", localPageIdle, localPageTokenLife))
	return page.serve(ctx)
}

func webShow(out io.Writer, req webRequest, link, note string) {
	if req.overview && !req.board {
		link += "&to=overview"
	}
	if req.bare {
		fmt.Fprintln(out, link)
		if req.noteWriter != nil {
			fmt.Fprintln(req.noteWriter, note)
		}
	} else {
		fmt.Fprintf(out, "%s: %s\n%s\n", req.label, link, note)
	}
	if req.open {
		usageOpen(link)
	}
}

// webStartWatcher: a watcher runs or was started, so the page is coming. False when Partyline's
// tmux server is not up, since a watcher exits at once without it.
func webStartWatcher() bool {
	if !tmuxServerUp() {
		return false
	}
	if watcherAlive() {
		return true
	}
	return spawnWatcher() == nil
}

// webWaitLive waits for a live page server, for at most d.
func webWaitLive(ctx context.Context, d time.Duration) (string, bool) {
	for end := time.Now().Add(d); ctx.Err() == nil; {
		if port, ok := liveLocalPage(); ok {
			return port, true
		}
		if time.Now().After(end) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", false
}
