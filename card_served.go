package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// How long the local page waits for the browser to load the card, and how long it believes a tab
// that has stopped asking is still open. A browser slows a hidden tab's timers to one a minute.
var (
	cardLoadWait  = time.Minute
	cardQuietWait = 5 * time.Minute
)

// cardServed opens the card on the local page server (localpage.go), with that server's token,
// Host and cookie rules, in the default browser.
func cardServed(ctx context.Context, s *cardSession) (*cardWindow, error) {
	page, err := newLocalPage()
	if err != nil {
		return nil, err
	}
	w := &cardWindow{display: "browser", events: make(chan cardEvent, 8), gone: make(chan struct{})}
	life, stop := context.WithCancel(ctx)
	var mu sync.Mutex
	var seen time.Time
	shown := 0 // the version the tab was last served
	touch := func() { mu.Lock(); seen = time.Now(); mu.Unlock() }
	send := func(e cardEvent) {
		select {
		case w.events <- e:
		case <-life.Done():
		}
	}
	// "/{$}" is the page itself; every other path keeps the server's own rules.
	page.read("/{$}", func(rw http.ResponseWriter, _ *http.Request) {
		doc, kept, rev := s.current()
		touch()
		mu.Lock()
		shown = rev
		mu.Unlock()
		rw.Header().Set("Content-Security-Policy", cardHostPolicy(doc, "served"))
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(rw, cardHostDocument(doc, kept, rev, "served"))
	})
	page.read("/api/card/poll", func(rw http.ResponseWriter, _ *http.Request) {
		_, _, rev := s.current()
		touch()
		rw.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(rw, `{"rev":%d}`+"\n", rev)
	})
	page.change("/api/card/event", func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, cardEventLimit+1))
		e, ok := cardEventFrom(body)
		if err != nil || !ok {
			http.Error(rw, "refused: not a card event", http.StatusBadRequest)
			return
		}
		touch()
		_, _, rev := s.current()
		mu.Lock()
		showing := shown
		mu.Unlock()
		switch {
		case e.Event == "kept" && e.Rev == showing && e.Rev != rev:
			// The tab saw that the card was replaced and reports its answers before it reloads.
			s.keep(e.Answers)
		case e.Event == "kept" || e.Rev != rev:
			http.Error(rw, "this card was replaced; the page reloads to its next version", http.StatusConflict)
			return
		default:
			send(e)
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	// The tab says goodbye with a beacon, which cannot carry a header: the token is the body.
	page.mux.HandleFunc("/api/card/bye", func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		origin := r.Header.Get("Origin")
		if r.Method != http.MethodPost || !same(string(body), page.token) || (origin != "" && origin != "http://"+r.Host) {
			http.Error(rw, "refused: this request needs the page's token", http.StatusForbidden)
			return
		}
		_, _, rev := s.current()
		send(cardEvent{Event: "closed", Rev: rev})
		rw.WriteHeader(http.StatusNoContent)
	})
	go func() {
		defer close(w.gone)
		_ = page.serve(life)
	}()
	go func() {
		opened := time.Now()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-tick.C:
				mu.Lock()
				last := seen
				mu.Unlock()
				if (last.IsZero() && time.Since(opened) > cardLoadWait) || (!last.IsZero() && time.Since(last) > cardQuietWait) {
					stop()
					return
				}
			}
		}
	}()
	w.close = stop
	cardBrowser(page.address())
	return w, nil
}
