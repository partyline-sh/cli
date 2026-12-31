package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// webServing starts the watcher's page and stops it at the end of the test.
func webServing(t *testing.T) *localPage {
	t.Helper()
	page, err := newWebPage(webByWatcher)
	if err != nil {
		t.Fatal(err)
	}
	page.stay = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- page.serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return page
}

func webAskTimer(t *testing.T, port string, c *http.Cookie) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+"/api/session", nil)
	req.AddCookie(c)
	req.Header.Set(localPageTimerHeader, "1")
	res, err := webTestClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

// The sign-in lasts 30 days from the sign-in, whatever renewals happened since: a renewed cookie
// keeps its sign-in time, and one signed in longer ago is refused even if renewed a moment ago.
func TestWebCookieLifeIsFromSignIn(t *testing.T) {
	newUsageFixture(t)
	webTestPort(t)
	page := webServing(t)
	c := webSignIn(t, page.port)
	if c.Name != webCookieName {
		t.Fatalf("cookie name %q, want %q whatever the port", c.Name, webCookieName)
	}
	secret, _ := readWebSecret()
	now := time.Now()
	login := now.Add(-20 * 24 * time.Hour)
	old := &http.Cookie{Name: c.Name, Value: webCookieValue(secret, login, now.Add(-2*webCookieRenew))}
	res := webAskWith(t, page.port, "/api/session", old)
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		t.Fatalf("a renewable cookie: %d, cookies %v", res.StatusCode, res.Cookies())
	}
	renewed := res.Cookies()[0]
	if got, _, _ := strings.Cut(renewed.Value, "."); got != strconv.FormatInt(login.Unix(), 10) {
		t.Fatalf("renewal moved the sign-in time: %q", renewed.Value)
	}
	if left := time.Duration(renewed.MaxAge) * time.Second; left > webCookieLife-20*24*time.Hour+time.Minute {
		t.Fatalf("a renewed cookie lives %s past its sign-in's 30 days", left)
	}
	stale := &http.Cookie{Name: c.Name, Value: webCookieValue(secret, now.Add(-webCookieLife-time.Hour), now.Add(-time.Minute))}
	if res := webAskWith(t, page.port, "/api/session", stale); res.StatusCode != http.StatusForbidden {
		t.Fatalf("a cookie signed in more than 30 days ago, renewed a minute ago, got %d", res.StatusCode)
	}
	idle := &http.Cookie{Name: c.Name, Value: webCookieValue(secret, now.Add(-10*24*time.Hour), now.Add(-webCookieIdle-time.Hour))}
	if res := webAskWith(t, page.port, "/api/session", idle); res.StatusCode != http.StatusForbidden {
		t.Fatalf("a cookie not used for longer than the idle limit got %d", res.StatusCode)
	}
}

// The page's own timer does not renew the cookie: an open tab nobody looks at does not stay
// signed in.
func TestWebTimerDoesNotRenew(t *testing.T) {
	newUsageFixture(t)
	webTestPort(t)
	page := webServing(t)
	webSignIn(t, page.port)
	secret, _ := readWebSecret()
	now := time.Now()
	old := &http.Cookie{Name: webCookieName, Value: webCookieValue(secret, now.Add(-3*24*time.Hour), now.Add(-2*webCookieRenew))}
	if res := webAskTimer(t, page.port, old); res.StatusCode != http.StatusOK || len(res.Cookies()) != 0 {
		t.Fatalf("a timer request: %d, cookies %v", res.StatusCode, res.Cookies())
	}
}

// A port held by something that is not this Partyline is not passed over: nothing is served, and
// every surface says which port and how to choose another. `ptln web --port N` moves it and keeps
// the choice.
func TestWebPortTakenRefusesAndPortMoves(t *testing.T) {
	newUsageFixture(t)
	first := webTestPort(t)
	other, err := net.Listen("tcp4", ":"+strconv.Itoa(first))
	if err != nil {
		t.Skip("cannot hold the port: ", err)
	}
	defer other.Close()
	_, err = newWebPage(webByWatcher)
	var taken *webPortTaken
	if !errors.As(err, &taken) || taken.port != first || !strings.Contains(err.Error(), "ptln web --port") {
		t.Fatalf("with %d taken: %v", first, err)
	}
	if _, kept := webPortWanted(); kept {
		t.Fatal("a refused start kept a port")
	}
	var out strings.Builder
	webStatus(&out)
	if !strings.Contains(out.String(), "taken by another program") || !strings.Contains(out.String(), "ptln web --port") {
		t.Fatalf("status:\n%s", out.String())
	}
	if err := webServe(context.Background(), &out, webRequest{bare: true}); err == nil || !strings.Contains(err.Error(), "ptln web --port") {
		t.Fatalf("ptln web: %v", err)
	}
	if left, _ := os.ReadDir(localPageTokensDir()); len(left) != 0 {
		t.Fatalf("a link was minted for a page that is not served: %v", left)
	}
	if blocked := webPortBlocked(); blocked != first {
		t.Fatalf("the blocked port recorded for the menu and the tray is %d", blocked)
	}
	// A deliberate move.
	if err := webSetPort(first + 1); err != nil {
		t.Fatal(err)
	}
	if p, kept := webPortWanted(); !kept || p != first+1 {
		t.Fatalf("web_port %d kept %v", p, kept)
	}
	page, err := newWebPage(webByWatcher)
	if err != nil {
		t.Fatal(err)
	}
	defer page.ln.Close()
	if page.port != strconv.Itoa(first+1) || webPortBlocked() != 0 {
		t.Fatalf("after --port: served on %s, blocked %d", page.port, webPortBlocked())
	}
	if err := webSetPort(first); err == nil {
		t.Fatal("--port accepted a port another program holds")
	}
}

// A secret file that cannot be used stops `ptln web` before a link is printed, with the fix.
func TestWebBadSecretStopsBeforeTheLink(t *testing.T) {
	newUsageFixture(t)
	webTestPort(t)
	page := webServing(t)
	_ = page
	if _, err := webSecret(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(webSecretPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err := webServe(context.Background(), &out, webRequest{bare: true})
	if err == nil || !strings.Contains(err.Error(), "ptln web logout") || strings.Contains(out.String(), "token=") {
		t.Fatalf("err %v, printed %q", err, out.String())
	}
}

// Only one page server runs at a time: the second start waits for the first's lock rather than
// choosing a port of its own, and a first start racing another keeps one port.
func TestWebOneServerAtATime(t *testing.T) {
	newUsageFixture(t)
	first := webTestPort(t)
	var wg sync.WaitGroup
	pages := make([]*localPage, 2)
	errs := make([]error, 2)
	for i := range pages {
		wg.Add(1)
		go func(i int) { defer wg.Done(); pages[i], errs[i] = newWebPage(webByCommand) }(i)
	}
	wg.Wait()
	served := 0
	for i, p := range pages {
		if errs[i] == nil {
			served++
			defer p.close()
			if p.port != strconv.Itoa(first) {
				t.Errorf("served on %s, want %d", p.port, first)
			}
		} else if !errors.Is(errs[i], errWebPageBusy) {
			t.Errorf("second start: %v", errs[i])
		}
	}
	if served != 1 {
		t.Fatalf("%d servers started", served)
	}
	if p, _ := webPortWanted(); p != first {
		t.Fatalf("web_port %d", p)
	}
}

// The ctrl-\ menu says when the page's port is taken, and how to choose another.
func TestMenuSaysThePortIsTaken(t *testing.T) {
	newUsageFixture(t)
	webSetBlocked(57999)
	if got := menuWebAddress(); !strings.Contains(got, "port 57999 is taken") || !strings.Contains(got, "ptln web --port") {
		t.Fatalf("menu note %q", got)
	}
	webSetBlocked(0)
	if got := menuWebAddress(); got != "" {
		t.Fatalf("nothing served, nothing blocked: %q", got)
	}
}

// The watcher's page follows a deliberate move: `ptln web --port N` keeps N and the page moves
// within seconds.
func TestWebWatcherFollowsAPortMove(t *testing.T) {
	newUsageFixture(t)
	first := webTestPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { webWatch(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	if got, ok := webWaitLive(context.Background(), 5*time.Second); !ok || got != strconv.Itoa(first) {
		t.Fatalf("served on %q", got)
	}
	if err := webSetPort(first + 1); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if got, ok := liveLocalPage(); ok && got == strconv.Itoa(first+1) {
			return
		}
	}
	t.Fatal("the page did not move")
}
