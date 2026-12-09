package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Showing a card: where it goes (the macOS viewer, the local page in a browser, or nowhere), the
// session that holds it while it is open, and what the tool call is told.

// cardScriptsNotRun is said whenever a card that has scripts is shown in a browser, where a card's
// scripts never run (card_page.go).
const cardScriptsNotRun = "Shown in a browser: the card's scripts were not run."

// cardResult is what a card's tool call returns.
type cardResult struct {
	Action     string            `json:"action,omitempty"`
	Answers    map[string]string `json:"answers,omitempty"`
	Status     string            `json:"status,omitempty"`  // queued, updated, replaced, written, opened, closed, cancelled, dismissed
	Display    string            `json:"display,omitempty"` // viewer, browser, terminal, file or none
	Path       string            `json:"path,omitempty"`
	Screenshot string            `json:"screenshot,omitempty"`
	Detail     string            `json:"detail,omitempty"`
}

// text is the tool result. An answered card always carries its answers, even when there are none.
func (r cardResult) text() string {
	type plain cardResult
	out := struct {
		Action  string          `json:"action,omitempty"`
		Answers json.RawMessage `json:"answers,omitempty"`
		plain
	}{Action: r.Action, plain: plain(r)}
	out.plain.Action, out.plain.Answers = "", nil
	if r.Action != "" {
		if r.Answers == nil {
			r.Answers = map[string]string{}
		}
		out.Answers, _ = json.Marshal(r.Answers)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// Seams for tests: nothing below opens a window, a browser or a tmux popup when these are replaced.
var (
	cardPresent = presentPanel
	cardOwner   = panelPane
	cardDisplay = cardDisplayHere
	cardBrowser = openBrowser
)

// cardDisplayHere says where a card can be shown on this machine: "viewer" (ptln-show beside the
// binary, the same test graphical previews use), "browser" (the local page, opened in the default
// browser), or "none" when no window can be opened.
func cardDisplayHere() string {
	if _, err := showViewerPath(); err == nil {
		return "viewer"
	}
	// SSH_CONNECTION and SSH_TTY are OpenSSH's: set in a remote login, where opening a browser
	// would open it on a screen nobody is looking at, or fail.
	remote := strings.TrimSpace(os.Getenv("SSH_CONNECTION")) != "" || strings.TrimSpace(os.Getenv("SSH_TTY")) != ""
	switch runtime.GOOS {
	case "darwin":
		if !remote {
			return "browser"
		}
	case "linux":
		// DISPLAY (X11) and WAYLAND_DISPLAY are the desktop's: without either there is no screen,
		// and with SSH forwarding DISPLAY is set and a browser can open.
		screen := strings.TrimSpace(os.Getenv("DISPLAY")) != "" || strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
		if _, err := exec.LookPath("xdg-open"); err == nil && screen {
			return "browser"
		}
	}
	return "none"
}

// cardScratch is where Partyline keeps what a card leaves on disk: the page the viewer loads, a
// card written out because no window could be opened, screenshots. Beside the loops' scratch
// folders, private to this user.
func cardScratch() (string, error) {
	root, err := loopScratchRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(root), "cards")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// cardScratchFile makes an empty private file there and forgets the ones from last week.
func cardScratchFile(pattern string) (string, error) {
	dir, err := cardScratch()
	if err != nil {
		return "", err
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			info, err := e.Info()
			if err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > 7*24*time.Hour &&
				(strings.HasPrefix(e.Name(), "card-") || strings.HasPrefix(e.Name(), "shot-") || strings.HasPrefix(e.Name(), "view-")) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	return f.Name(), f.Close()
}

// cardDesk presents cards for one MCP server, which is one engine session in one tmux pane.
type cardDesk struct {
	life  context.Context
	pane  string
	slots chan struct{}
	mu    sync.Mutex
	open  map[string]*cardSession // open cards that were given an id
}

func newCardDesk(life context.Context, pane string, slots chan struct{}) *cardDesk {
	return &cardDesk{life: life, pane: pane, slots: slots, open: map[string]*cardSession{}}
}

// present shows a card and returns the tool result. A note returns once it is queued; a card
// with actions returns when the person presses one, closes the card, or the call is cancelled.
func (d *cardDesk) present(ctx context.Context, r cardRequest, want *showShot) (string, error) {
	doc, err := r.accept()
	if err != nil {
		return "", err
	}
	if want != nil {
		if err := want.validate(); err != nil {
			return "", err
		}
	}
	if _, err := cardOwner(d.pane); err != nil {
		return "", err
	}
	display := cardDisplay()
	var shot *shotJob
	if display == "viewer" {
		if shot, err = newShotJob(want); err != nil {
			return "", err
		}
	}
	// noShot says, in a result, that a screenshot was asked for where none can be taken.
	noShot := func(text string, err error) (string, error) {
		var r cardResult
		if err != nil || want == nil || json.Unmarshal([]byte(text), &r) != nil {
			return text, err
		}
		if r.Detail != "" {
			r.Detail += " "
		}
		r.Detail += shotUnavailable
		return r.text(), nil
	}
	if display == "none" {
		if len(doc.Actions) > 0 {
			return noShot(d.inTerminal(ctx, doc))
		}
		return noShot(cardToFile(doc))
	}
	// unscripted says, in a result, that a browser showed the card without running its scripts.
	unscripted := func(text string, err error) (string, error) {
		var r cardResult
		if err != nil || display != "browser" || len(doc.Scripts) == 0 || json.Unmarshal([]byte(text), &r) != nil || r.Status == "replaced" {
			return text, err
		}
		if r.Detail != "" {
			r.Detail += " "
		}
		r.Detail += cardScriptsNotRun
		return r.text(), nil
	}
	// queued is the result of a card nobody waits on, with its screenshot when one was asked for.
	queued := func(status string) (string, error) {
		r := cardResult{Status: status, Display: display}
		if err := shot.wait(ctx, &r); err != nil {
			return "", err
		}
		if display != "viewer" {
			return unscripted(noShot(r.text(), nil))
		}
		return r.text(), nil
	}
	// answered waits for the person, then adds the screenshot to their answer.
	answered := func(s *cardSession, wait chan cardOutcome) (string, error) {
		text, err := unscripted(d.await(ctx, s, wait))
		var r cardResult
		if err != nil || want == nil || json.Unmarshal([]byte(text), &r) != nil {
			return text, err
		}
		if display != "viewer" {
			return noShot(text, nil)
		}
		if err := shot.wait(ctx, &r); err != nil {
			return "", err
		}
		return r.text(), nil
	}
	// An open card with this id is replaced where it is. Otherwise this is a new window.
	d.mu.Lock()
	if s := d.open[doc.ID]; s != nil && doc.ID != "" {
		if wait, ok := s.replace(doc, shot); ok {
			d.mu.Unlock()
			if wait == nil {
				return queued("updated")
			}
			return answered(s, wait)
		}
	}
	select {
	case d.slots <- struct{}{}:
	default:
		d.mu.Unlock()
		return "", errors.New("this session already has eight pending previews")
	}
	life, cancel := context.WithCancel(d.life)
	s := &cardSession{doc: doc, rev: 1, cancel: cancel, changed: make(chan struct{}, 1), shot: shot}
	var wait chan cardOutcome
	if len(doc.Actions) > 0 {
		wait = make(chan cardOutcome, 1)
		s.wait = wait
	}
	if doc.ID != "" {
		d.open[doc.ID] = s
	}
	d.mu.Unlock()
	go func() {
		defer func() { <-d.slots }()
		defer cancel()
		p := panelPresentation{Show: true, panelQuestion: panelQuestion{Kind: "card", Question: doc.Title}, Card: s}
		text, err := cardPresent(life, d.pane, p)
		d.mu.Lock()
		if d.open[doc.ID] == s {
			delete(d.open, doc.ID)
		}
		s.end()
		d.mu.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "show:", err)
		}
		s.finish(cardOutcome{text, err})
	}()
	if wait == nil {
		return queued("queued")
	}
	return answered(s, wait)
}

// await is a call waiting for its card's answer.
func (d *cardDesk) await(ctx context.Context, s *cardSession, wait chan cardOutcome) (string, error) {
	select {
	case o := <-wait:
		return o.text, o.err
	case <-ctx.Done():
		// Nobody is waiting for this answer any more. If the card is still this call's, take it down.
		s.mu.Lock()
		mine := s.wait == wait
		s.mu.Unlock()
		if mine {
			s.cancel()
		}
		return "", ctx.Err()
	}
}

// askCard is `ask kind: card`.
func (d *cardDesk) askCard(ctx context.Context, q panelQuestion) (string, error) {
	card := *q.Card
	if card.Title == "" {
		card.Title = q.Question
	}
	return d.present(ctx, card, nil)
}

// showCard is `show kind: card`.
func (d *cardDesk) showCard(ctx context.Context, r showRequest) (string, error) {
	if r.Card == nil {
		return "", errors.New("kind card needs a card: {title, body, actions?, id?, width?}")
	}
	if r.Path != "" || r.Text != "" || r.URL != "" || r.Table != nil || r.Chart != nil || r.WantsApproval {
		return "", errors.New("a card takes only its own fields; its buttons are its actions")
	}
	card := *r.Card
	if card.Title == "" {
		card.Title = r.Title
	}
	return d.present(ctx, card, r.Screenshot)
}
