package main

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const panelDismissed = "no answer, ask in chat"
const panelPoll = 350 * time.Millisecond

type panelOwner struct{ Window, PID string }

func panelPane(pane string) (panelOwner, error) {
	if !uiPaneID.MatchString(pane) {
		return panelOwner{}, errors.New("ask requires a Partyline tmux pane")
	}
	b, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_id} #{window_id} #{pane_pid} #{pane_dead}").Output()
	f := strings.Fields(string(b))
	if err != nil || len(f) != 4 || f[0] != pane || f[3] != "0" {
		return panelOwner{}, errors.New("asking session has exited")
	}
	return panelOwner{f[1], f[2]}, nil
}

// Resolve each client's selected window, never tmux's global most-recent client.
func panelClient(window string, idle bool) (gateClient, bool) {
	b, err := tmuxCmd("list-clients", "-F", "#{window_id}\t#{client_name}\t#{client_activity}\t#{client_width}\t#{client_height}").Output()
	if err != nil {
		return gateClient{}, false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 || f[0] != window {
			continue
		}
		sec, e := strconv.ParseInt(f[2], 10, 64)
		w, e2 := strconv.Atoi(f[3])
		h, e3 := strconv.Atoi(f[4])
		if e != nil || e2 != nil || e3 != nil || w < 12 || h < 6 {
			continue
		}
		c := gateClient{Name: f[1], Activity: time.Unix(sec, 0), Width: w, Height: h}
		if !idle || time.Since(c.Activity) >= gateIdleFor {
			return c, true
		}
	}
	return gateClient{}, false
}

func panelLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func panelSeatPath() string { return filepath.Join(stateDir(), "ask-popup.lock") }
func panelSeatBusy() bool {
	if !fileExists(panelSeatPath()) {
		return false
	}
	f, err := panelLock(panelSeatPath())
	if err != nil {
		return true
	}
	f.Close()
	return false
}

type panelReply struct {
	Index   int
	Comment string
}

func (q panelQuestion) options() []string {
	switch q.Kind {
	case "choices":
		return q.Choices
	case "yesno":
		return []string{"Yes", "No"}
	}
	return []string{"Close"}
}
func askTerminal(ctx context.Context, pane string, q panelQuestion) (string, error) {
	return presentPanel(ctx, pane, panelPresentation{panelQuestion: q})
}
func presentPanel(ctx context.Context, pane string, q panelPresentation) (string, error) {
	owner, err := panelPane(pane)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(stateDir(), 0700); err != nil {
		return "", err
	}
	ticker := time.NewTicker(panelPoll)
	defer ticker.Stop()
	needsMarker := !q.Show || q.Review || len(q.Actions) > 0 || (q.Card != nil && q.Card.asks())
	var slot *os.File
	for {
		current, err := panelPane(pane)
		if err != nil || current != owner {
			return q.left(), nil
		}
		if needsMarker && slot == nil {
			slot, err = panelLock(filepath.Join(stateDir(), "ask-"+pane+".lock"))
			if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
				return "", err
			}
			if slot != nil {
				defer slot.Close()
				if err = tmuxCmd("set-option", "-p", "-t", pane, "@ptln_ask", "1").Run(); err != nil {
					return "", err
				}
				defer func() { _ = tmuxCmd("set-option", "-pu", "-t", pane, "@ptln_ask").Run() }()
			}
		}
		if (!needsMarker || slot != nil) && !gateOpen() && !chatPopupOpen() && !updatePopupOpen() {
			if c, ok := panelClient(owner.Window, true); ok {
				seat, err := panelLock(panelSeatPath())
				if err == nil {
					answer, done, err := offerPanel(ctx, pane, owner, c, q)
					seat.Close()
					if err != nil || done {
						return answer, err
					}
				} else if !errors.Is(err, syscall.EWOULDBLOCK) {
					return "", err
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

// Keep the payload off the tmux command line and filesystem. The child reads
// it from a private, per-request socket. Closing the socket cancels its UI.
func offerPanel(ctx context.Context, pane string, owner panelOwner, c gateClient, q panelPresentation) (string, bool, error) {
	if q.File != "" {
		return nativePanel(ctx, pane, owner, q)
	}
	if q.Card != nil {
		return cardPanel(ctx, pane, owner, q)
	}
	if q.App != "" {
		return appPanel(ctx, pane, owner, q)
	}
	dir, err := os.MkdirTemp("/tmp", "ptln-ask-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", path)
	if err != nil {
		return "", false, err
	}
	defer ln.Close()
	w, h := gatePopupSize(c.Width, c.Height)
	popup := popupUIEnvironment([]string{"display-popup", "-c", c.Name, "-t", pane, "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-T", " Partyline ", selfExe(), "_ask-popup", path})
	for i, word := range popup {
		popup[i] = shQuote(word)
	}
	// Evaluate the window guard in tmux's command queue. A switch after
	// list-clients but before the popup command must leave the request pending.
	cmd := tmuxCmd("if-shell", "-F", "-t", pane, "#{window_active}", strings.Join(popup, " "))
	// Validate again after sizing and resolving the popup environment.
	active, ok := panelClient(owner.Window, true)
	if !ok || active.Name != c.Name {
		return "", false, nil
	}
	if err = cmd.Start(); err != nil {
		return "", false, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	type connection struct {
		conn net.Conn
		err  error
	}
	connected := make(chan connection)
	running, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		conn, e := ln.Accept()
		select {
		case connected <- connection{conn, e}:
		case <-running.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}()
	var conn net.Conn
	select {
	case <-ctx.Done():
		return "", false, ctx.Err()
	case <-exited:
		return "", false, nil
	case <-time.After(5 * time.Second):
		return "", false, nil
	case in := <-connected:
		if in.err != nil {
			return "", false, in.err
		}
		conn = in.conn
	}
	defer conn.Close()
	active, ok = panelClient(owner.Window, false)
	if !ok || active.Name != c.Name {
		return "", false, nil
	}
	if err = json.NewEncoder(conn).Encode(q); err != nil {
		return "", false, err
	}
	replies := make(chan panelReply, 1)
	go func() {
		var r panelReply
		if err := json.NewDecoder(conn).Decode(&r); err == nil {
			replies <- r
		}
		close(replies)
	}()
	tick := time.NewTicker(panelPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case r, ok := <-replies:
			if !ok {
				return "", false, nil
			}
			if len(q.Actions) > 0 {
				answer, err := cardTerminalReply(q.Actions, r.Index)
				return answer, err == nil, err
			}
			if q.Show {
				decision := "closed"
				if q.Review {
					switch r.Index {
					case 0:
						decision = "approved"
					case 1:
						decision = "request_changes"
					case -1:
						decision = "cancelled"
					default:
						return "", false, errors.New("invalid review decision")
					}
				}
				return decisionText(decision, r.Comment), true, nil
			}
			if r.Index == -1 {
				return panelDismissed, true, nil
			}
			choices := q.options()
			if r.Index < 0 || r.Index >= len(choices) {
				return "", false, fmt.Errorf("invalid panel selection")
			}
			return choices[r.Index], true, nil
		case <-tick.C:
			current, err := panelPane(pane)
			if err != nil || current != owner {
				return q.left(), true, nil
			}
			active, ok := panelClient(owner.Window, false)
			if !ok || active.Name != c.Name {
				return "", false, nil
			}
		}
	}
}
func runAskPopup(args []string) error {
	if len(args) != 1 {
		return errors.New("missing panel socket")
	}
	conn, err := net.Dial("unix", args[0])
	if err != nil {
		return err
	}
	defer conn.Close()
	var q panelPresentation
	if err = json.NewDecoder(conn).Decode(&q); err != nil {
		return err
	}
	if !q.Show || q.Kind == "table" || q.Kind == "chart" {
		if err = q.validate(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { var b [1]byte; _, _ = conn.Read(b[:]); cancel() }()
	popup := newAskModel(q.panelQuestion)
	popup.body = q.Body
	popup.review = q.Review
	if len(q.Options) > cardActionLimit {
		return errors.New("too many card actions")
	}
	for _, label := range q.Options {
		if !panelText(label, 60) {
			return errors.New("invalid card action")
		}
	}
	popup.custom = q.Options
	model, err := tea.NewProgram(popup, tea.WithContext(ctx)).Run()
	if err != nil {
		return err
	}
	return json.NewEncoder(conn).Encode(panelReply{Index: model.(askModel).answer, Comment: model.(askModel).comment})
}
