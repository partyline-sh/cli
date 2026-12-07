package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Screenshots are the viewer's: the result carries the path Partyline chose, or says why not.
func TestShowScreenshotOfACardOrAnApp(t *testing.T) {
	cardSeams(t, "viewer")
	prevWindow, prevWait, prevKeep := cardWindowFor, shotWait, cardKeepWait
	t.Cleanup(func() { cardWindowFor, shotWait, cardKeepWait = prevWindow, prevWait, prevKeep })
	cardKeepWait = 20 * time.Millisecond // the stand-in viewer never reports the card's answers
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	note := &cardRequest{ID: "timings", Title: "Test timings", Body: `<svg width="10" height="10"></svg>`}
	result := func(text string) cardResult {
		t.Helper()
		var r cardResult
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		return r
	}

	// A stand-in for the viewer: it captures when asked, the way report says.
	type fake struct {
		window *cardWindow
		asked  chan *shotJob
	}
	windows := make(chan fake, 4)
	var how atomic.Value
	how.Store("taken")
	var all []*cardWindow
	var allMu sync.Mutex
	drain := func() {
		t.Helper()
		allMu.Lock()
		for _, w := range all {
			select {
			case <-w.gone:
			default:
				close(w.gone)
			}
		}
		allMu.Unlock()
		deadline := time.Now().Add(5 * time.Second)
		for len(desk.slots) != 0 {
			if time.Now().After(deadline) {
				t.Fatal("a card outlived its window")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	cardWindowFor = func(context.Context, *cardSession) (*cardWindow, error) {
		f := fake{&cardWindow{display: "viewer", events: make(chan cardEvent, 8), gone: make(chan struct{}), close: func() {}}, make(chan *shotJob, 4)}
		f.window.snapshot = func() {}
		f.window.load = func() error { return nil }
		allMu.Lock()
		all = append(all, f.window)
		allMu.Unlock()
		f.window.shoot = func(job *shotJob) {
			defer func() { f.asked <- job }()
			switch how.Load() {
			case "taken":
				_ = os.WriteFile(job.path, []byte("\x89PNG\r\n\x1a\n"), 0o600)
				f.window.events <- cardEvent{Event: "screenshot", Path: job.path}
			case "elsewhere":
				f.window.events <- cardEvent{Event: "screenshot", Path: filepath.Join(filepath.Dir(job.path), "other.png")}
			case "empty":
				f.window.events <- cardEvent{Event: "screenshot", Path: job.path}
			case "error":
				f.window.events <- cardEvent{Event: "screenshot", Error: "no image\x1b[31m"}
			case "closes":
				close(f.window.gone)
			}
		}
		windows <- f
		return f.window, nil
	}

	answer, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: note, Screenshot: &showShot{Width: 900, Height: 500, Scheme: "dark"}})
	if err != nil {
		t.Fatal(err)
	}
	r := result(answer)
	scratch, _ := cardScratch()
	if r.Status != "queued" || r.Display != "viewer" || filepath.Dir(r.Screenshot) != scratch || !strings.HasPrefix(filepath.Base(r.Screenshot), "shot-") || !strings.HasSuffix(r.Screenshot, ".png") || r.Detail != "" {
		t.Fatalf("screenshot result %q", answer)
	}
	first := <-windows
	job := <-first.asked
	if job.path != r.Screenshot || !slices.Equal(job.args(600), []string{"--width", "900", "--height", "500", "--scheme", "dark"}) {
		t.Fatalf("the viewer was asked for %s %v", job.path, job.args(600))
	}
	if j := (&shotJob{spec: showShot{Width: 800}}); !slices.Equal(j.args(600), []string{"--width", "800", "--height", "600"}) {
		t.Fatalf("default size %v", j.args(600))
	}
	// A new version of the card with a screenshot: the same window is asked again, after it loads.
	answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: note, Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Status != "updated" || r.Screenshot == "" || r.Screenshot == job.path {
		t.Fatalf("screenshot of the next version %q, %v", answer, err)
	}
	if again := <-first.asked; again.path != r.Screenshot {
		t.Fatal("the next version's screenshot went elsewhere")
	}
	// What can go wrong is said in the result, and no path is given.
	for report, said := range map[string]string{
		"elsewhere": "did not ask for",
		"empty":     "wrote no image",
		"error":     "could not take the screenshot: no image[31m",
	} {
		how.Store(report)
		answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: note, Screenshot: &showShot{Width: 900}})
		if r = result(answer); err != nil || r.Screenshot != "" || !strings.Contains(r.Detail, said) {
			t.Errorf("%s: %q, %v", report, answer, err)
		}
		<-first.asked
	}
	// No file is left behind for a screenshot that was not taken.
	if left, _ := filepath.Glob(filepath.Join(scratch, "shot-*.png")); len(left) != 2 {
		t.Errorf("screenshots on disk: %v", left)
	}
	how.Store("closes")
	answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: note, Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Screenshot != "" || !strings.Contains(r.Detail, "closed before the screenshot") {
		t.Errorf("window closed first: %q, %v", answer, err)
	}
	// A card that asks: the screenshot comes with the answer.
	how.Store("taken")
	done := make(chan string, 1)
	go func() {
		text, _ := desk.showCard(t.Context(), showRequest{Kind: "card", Screenshot: &showShot{Width: 640},
			Card: &cardRequest{Title: "Pick", Body: "<p>x</p>", Actions: []cardAction{{ID: "ok", Label: "OK"}}}})
		done <- text
	}()
	second := <-windows
	<-second.asked
	second.window.events <- cardEvent{Event: "result", Rev: 1, Action: "ok"}
	if r = result(<-done); r.Action != "ok" || r.Screenshot == "" || r.Display != "viewer" {
		t.Fatalf("answer with a screenshot: %+v", r)
	}
	// A window that is still waiting for its turn: the call does not wait for ever.
	drain()
	shotWait = 50 * time.Millisecond
	how.Store("silent")
	answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "Slow", Body: "<p>x</p>"}, Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Screenshot != "" || !strings.Contains(r.Detail, "not taken yet") {
		t.Errorf("no report in time: %q, %v", answer, err)
	}
	drain()
	shotWait = prevWait

	// An app: the viewer is started with the path and size, and its report is checked the same way.
	present := cardPresent
	shown := make(chan struct{})
	cardPresent = func(_ context.Context, _ string, p panelPresentation) (string, error) {
		if p.Shot == nil || !slices.Equal(p.Shot.args(760), []string{"--width", "1200", "--height", "760", "--scheme", "light"}) {
			t.Errorf("app presented with %+v", p.Shot)
			return "", nil
		}
		_ = os.WriteFile(p.Shot.path, []byte("\x89PNG"), 0o600)
		p.Shot.taken(cardEvent{Event: "screenshot", Path: p.Shot.path})
		close(shown)
		return cardResult{Status: "closed", Display: "viewer"}.text(), nil
	}
	answer, err = desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://127.0.0.1:3000/", Screenshot: &showShot{Width: 1200, Scheme: "light"}})
	if r = result(answer); err != nil || r.Status != "queued" || filepath.Dir(r.Screenshot) != scratch {
		t.Fatalf("app screenshot %q, %v", answer, err)
	}

	// Anywhere but the macOS viewer the card or app is still shown, and the result says there is no screenshot.
	<-shown
	drain()
	cardPresent = present
	opened := make(chan string, 4)
	cardBrowser = func(address string) { opened <- address }
	cardWindowFor = prevWindow
	cardDisplay = func() string { return "browser" }
	answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "Elsewhere", Body: "<p>x</p>"}, Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Status != "queued" || r.Display != "browser" || r.Screenshot != "" || r.Detail != shotUnavailable {
		t.Fatalf("card in the browser: %q, %v", answer, err)
	}
	openCardTab(t, <-opened).event(cardEvent{Event: "closed", Rev: 1})
	drain()
	answer, err = desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://127.0.0.1:3000/", Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Screenshot != "" || !strings.Contains(r.Detail, shotUnavailable) {
		t.Fatalf("app in the browser: %q, %v", answer, err)
	}
	cardDisplay = func() string { return "none" }
	answer, err = desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "Nowhere", Body: "<p>x</p>"}, Screenshot: &showShot{Width: 900}})
	if r = result(answer); err != nil || r.Display != "file" || r.Screenshot != "" || !strings.Contains(r.Detail, shotUnavailable) {
		t.Fatalf("card with no window: %q, %v", answer, err)
	}

	// The request itself.
	for _, bad := range []showShot{{}, {Width: 319}, {Width: 2401}, {Width: 800, Height: 199}, {Width: 800, Height: 4001}, {Width: 800, Scheme: "sepia"}} {
		if bad.validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
		if _, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "t", Body: "b"}, Screenshot: &bad}); err == nil {
			t.Errorf("a card accepted screenshot %+v", bad)
		}
		if _, err := desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://127.0.0.1:3000/", Screenshot: &bad}); err == nil {
			t.Errorf("an app accepted screenshot %+v", bad)
		}
	}
	if _, err := (showRequest{Kind: "text", Text: "x", Screenshot: &showShot{Width: 800}}).prepare(); err == nil {
		t.Error("a text preview accepted a screenshot")
	}
}
