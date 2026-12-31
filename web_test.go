package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// webTestFreePort is the first of n free loopback ports in a row; 0 when none was found.
func webTestFreePort(n int) int {
	for try := 0; try < 50; try++ {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0
		}
		first := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		ok := first+n <= 65535
		for p := first; ok && p < first+n; p++ {
			if l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p)); err != nil {
				ok = false
			} else {
				l.Close()
			}
		}
		if ok {
			return first
		}
	}
	return 0
}

// webTestPort gives the test a default port of its own with free ports after it, and a home with
// nothing kept.
func webTestPort(t *testing.T) int {
	t.Helper()
	prev := webPortDefault
	t.Cleanup(func() { webPortDefault = prev })
	webPortDefault = webTestFreePort(4)
	if webPortDefault == 0 {
		t.Skip("no run of free loopback ports")
	}
	if _, kept := webPortWanted(); kept {
		t.Fatal("the home already keeps a web_port")
	}
	return webPortDefault
}

func webTestClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// webSignIn opens a fresh link on port and returns the cookie it set.
func webSignIn(t *testing.T, port string) *http.Cookie {
	t.Helper()
	link, err := webLink(port, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := webTestClient().Get(link)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %d, cookies %v", res.StatusCode, res.Cookies())
	}
	// The same link again is refused: it worked once.
	again, err := webTestClient().Get(link)
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusForbidden {
		t.Fatalf("a sign-in link worked twice: %d", again.StatusCode)
	}
	return res.Cookies()[0]
}

// webAskWith asks path with the cookie and returns the response.
func webAskWith(t *testing.T, port, path string, c *http.Cookie) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+port+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	res, err := webTestClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

// The watcher's page has no idle shutdown, and goes when the watcher does.
func TestWebWatcherServesWhileItRuns(t *testing.T) {
	newUsageFixture(t)
	port := strconv.Itoa(webTestPort(t))
	prev := localPageIdle
	t.Cleanup(func() { localPageIdle = prev })
	localPageIdle = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { webWatch(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	got, ok := webWaitLive(context.Background(), 5*time.Second)
	if !ok || got != port {
		t.Fatalf("the watcher serves on %q (live %v), want %s", got, ok, port)
	}
	if rec, _ := readLocalPageRecord(); rec.By != webByWatcher || rec.PID != os.Getpid() {
		t.Fatalf("page.json = %+v", rec)
	}
	time.Sleep(10 * localPageIdle) // many idle periods, nobody asking
	if _, ok := liveLocalPage(); !ok {
		t.Fatal("the watcher's page stopped when idle")
	}
	c := webSignIn(t, port)
	if res := webAskWith(t, port, "/api/session", c); res.StatusCode != http.StatusOK {
		t.Fatalf("signed in, the page answered %d", res.StatusCode)
	}
	cancel()
	<-done
	if _, err := os.Stat(localPageRecordPath()); !os.IsNotExist(err) {
		t.Fatalf("page.json left after the watcher stopped: %v", err)
	}
}

// The port is chosen once and kept; a kept port is asked for again, whatever the default.
func TestWebPortKeptAndReused(t *testing.T) {
	newUsageFixture(t)
	first := webTestPort(t)
	serve := func() *localPage {
		t.Helper()
		page, err := newWebPage(webByWatcher)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := serve()
	if page.port != strconv.Itoa(first) {
		t.Fatalf("first start on %s, want %d", page.port, first)
	}
	if p, kept := webPortWanted(); !kept || p != first {
		t.Fatalf("web_port = %d (kept %v), want %d", p, kept, first)
	}
	page.close()
	webPortDefault = first + 2
	page = serve()
	defer page.close()
	if page.port != strconv.Itoa(first) {
		t.Fatalf("restart on %s, want the kept %d", page.port, first)
	}
}

// A browser stays signed in across a restart of the server; the cookie slides; logout signs every
// browser out and kills unused links.
func TestWebSignInLastsAndLogoutRotates(t *testing.T) {
	newUsageFixture(t)
	webTestPort(t)
	start := func() (*localPage, func()) {
		t.Helper()
		page, err := newWebPage(webByWatcher)
		if err != nil {
			t.Fatal(err)
		}
		page.stay = true
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- page.serve(ctx) }()
		return page, func() { cancel(); <-done }
	}
	page, stop := start()
	c := webSignIn(t, page.port)
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge < int(webCookieLife/time.Second)-5 || c.Name != webCookieName {
		t.Fatalf("cookie = %+v", c)
	}
	info, err := os.Stat(webSecretPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("web secret: %v, mode %v", err, info)
	}
	stop()

	// A restart (the watcher after an update): same port, the same cookie still works.
	page, stop = start()
	defer func() { stop() }()
	if res := webAskWith(t, page.port, "/api/session", c); res.StatusCode != http.StatusOK || len(res.Cookies()) != 0 {
		t.Fatalf("after a restart the cookie got %d, cookies %v", res.StatusCode, res.Cookies())
	}
	secret, _ := readWebSecret()
	// Older than a day: still good, and replaced by a fresh one. Older than the life: refused.
	now := time.Now()
	old := &http.Cookie{Name: c.Name, Value: webCookieValue(secret, now.Add(-2*webCookieRenew), now.Add(-2*webCookieRenew))}
	if res := webAskWith(t, page.port, "/api/session", old); res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		t.Fatalf("a two-day cookie: %d, cookies %v", res.StatusCode, res.Cookies())
	}
	for what, v := range map[string]string{
		"expired":                   webCookieValue(secret, now.Add(-webCookieLife-time.Minute), now.Add(-webCookieLife-time.Minute)),
		"dated ahead":               webCookieValue(secret, now.Add(time.Hour), now.Add(time.Hour)),
		"issued before its sign-in": webCookieValue(secret, now, now.Add(-time.Hour)),
		"another secret":            webCookieValue(strings.Repeat("ab", 32), now, now),
		"the date replaced":         strconv.FormatInt(now.Unix()-3600, 10) + "." + strings.SplitN(c.Value, ".", 2)[1],
	} {
		if res := webAskWith(t, page.port, "/api/session", &http.Cookie{Name: c.Name, Value: v}); res.StatusCode != http.StatusForbidden {
			t.Errorf("a cookie %s answered %d", what, res.StatusCode)
		}
	}

	// A link minted before logout, and the cookie, stop working; the secret is new and private.
	unused, err := webLink(page.port, false)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := webLogout(&out); err != nil || !strings.Contains(out.String(), "Signed out") {
		t.Fatalf("logout: %v %q", err, out.String())
	}
	if now, err := readWebSecret(); err != nil || now == secret {
		t.Fatalf("logout kept the secret (%v)", err)
	}
	if res := webAskWith(t, page.port, "/api/session", c); res.StatusCode != http.StatusForbidden {
		t.Fatalf("after logout the cookie got %d", res.StatusCode)
	}
	if res, err := webTestClient().Get(unused); err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("after logout an unused link got %v %v", res.StatusCode, err)
	}
	c = webSignIn(t, page.port) // and signing in again works
	if res := webAskWith(t, page.port, "/api/session", c); res.StatusCode != http.StatusOK {
		t.Fatalf("signed in again: %d", res.StatusCode)
	}

	// A secret file others can read is not used: nothing is let in.
	if err := os.Chmod(webSecretPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := webAskWith(t, page.port, "/api/session", c); res.StatusCode != http.StatusForbidden {
		t.Fatalf("with a readable secret the cookie got %d", res.StatusCode)
	}
	if page.headerToken() != "" {
		t.Fatal("a header token from a readable secret")
	}
}

// `ptln web --print` prints the link alone and opens nothing; without a running server and with
// Partyline's tmux server up, the command starts the watcher and the link is for its page.
func TestWebPrintAndStartsTheWatcher(t *testing.T) {
	newUsageFixture(t)
	port := strconv.Itoa(webTestPort(t))
	var opened atomic.Int32
	prevOpen, prevUp, prevSpawn := usageOpen, tmuxServerUp, spawnWatcher
	usageOpen = func(string) { opened.Add(1) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	tmuxServerUp = func() bool { return true }
	spawned := 0
	spawnWatcher = func() error { spawned++; go func() { webWatch(ctx); close(done) }(); return nil }
	t.Cleanup(func() {
		usageOpen, tmuxServerUp, spawnWatcher = prevOpen, prevUp, prevSpawn
		cancel()
		if spawned > 0 {
			<-done
		}
	})
	var out, note strings.Builder
	if err := webServe(context.Background(), &out, webRequest{bare: true, noteWriter: &note}); err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`^http://127\.0\.0\.1:` + port + `/\?token=[0-9a-f]{64}\n$`)
	if spawned != 1 || !line.MatchString(out.String()) || !strings.Contains(note.String(), "once, within 3m0s") || opened.Load() != 0 {
		t.Fatalf("spawned %d, printed %q, note %q, opened %d", spawned, out.String(), note.String(), opened.Load())
	}
	if rec, _ := readLocalPageRecord(); rec.By != webByWatcher {
		t.Fatalf("served by %q", rec.By)
	}
	// The board, opened: one link, landing on the board, handed to the browser.
	out.Reset()
	if err := webServe(context.Background(), &out, webRequest{label: "Web page", open: true, board: true}); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(strings.TrimPrefix(strings.SplitN(out.String(), "\n", 2)[0], "Web page: "))
	if spawned != 1 || opened.Load() != 1 || u.Query().Get("to") != "board" || u.Port() != port {
		t.Fatalf("spawned %d, opened %d, printed %q", spawned, opened.Load(), out.String())
	}
	if left, _ := os.ReadDir(localPageTokensDir()); len(left) != 2 {
		t.Fatalf("want two unused links' hashes, have %v", left)
	}
	var status strings.Builder
	webStatus(&status)
	if !strings.Contains(status.String(), "Running: yes, served by Partyline's background watcher") || !strings.Contains(status.String(), "Port: "+port+", web_port in "+filepath.Join(os.Getenv("HOME"), ".partyline", "settings.json")) {
		t.Fatalf("status:\n%s", status.String())
	}
}

// Not running: status names the address it will have.
func TestWebStatusNotRunning(t *testing.T) {
	newUsageFixture(t)
	port := webTestPort(t)
	var out strings.Builder
	webStatus(&out)
	for _, want := range []string{"Web page: http://127.0.0.1:" + strconv.Itoa(port) + "/", "Running: no", "the default"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, out.String())
		}
	}
}
