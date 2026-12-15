package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A browser without the cookie gets the sign-in page on the page's own routes, with the policy,
// styled by ui.css, which alone is served before the cookie; an API route keeps the one-line
// refusal, and a signed-in browser still gets the page.
func TestWebSignInPage(t *testing.T) {
	newUsageFixture(t)
	webTestPort(t)
	page, err := newWebPage(webByWatcher)
	if err != nil {
		t.Fatal(err)
	}
	page.stay = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- page.serve(ctx) }()
	defer func() { cancel(); <-done }()

	get := func(path string, c *http.Cookie) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+page.port+path, nil)
		if c != nil {
			req.AddCookie(c)
		}
		res, err := webTestClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, string(b)
	}
	for _, path := range []string{"/", "/board"} {
		res, body := get(path, nil)
		if res.StatusCode != http.StatusForbidden || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") || res.Header.Get("Content-Security-Policy") != localPagePolicy {
			t.Fatalf("%s: %d %q, policy %q", path, res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("Content-Security-Policy"))
		}
		for _, want := range []string{"⇧W", "Open web page", "ptln web", "ptln web --print", "3 minutes", "30 days", `href="/static/favicon.svg"`, `href="/static/ui.css"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the sign-in page lacks %q", path, want)
			}
		}
		if strings.Contains(body, "<script") || strings.Contains(body, "style=") || strings.Contains(body, "<style") || strings.Contains(body, "token") {
			t.Errorf("%s: the sign-in page has a script, an inline style or a token", path)
		}
	}
	if res, body := get("/api/session", nil); res.StatusCode != http.StatusForbidden || strings.Contains(body, "<html") {
		t.Errorf("/api/session: %d %q", res.StatusCode, body)
	}
	if res, body := get(webSignInIcon, nil); res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/svg+xml") || !strings.Contains(body, "<svg") {
		t.Errorf("signed-out favicon: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if res, body := get(webSignInStyle, nil); res.StatusCode != http.StatusOK || !strings.Contains(body, "--accent") {
		t.Errorf("ui.css before the cookie: %d", res.StatusCode)
	}
	for _, path := range []string{"/static/ui.js", "/static/usage.css", "/static/page.js"} {
		if res, _ := get(path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s before the cookie: %d", path, res.StatusCode)
		}
	}
	c := webSignIn(t, page.port)
	if res, body := get("/", c); res.StatusCode != http.StatusOK || strings.Contains(body, "Sign in<") {
		t.Errorf("signed in, / is %d", res.StatusCode)
	}
}

// ⇧W opens the web page from every screen but Sessions, which takes it as its Commands entry
// (TestMenuOpensTheLocalPage): the screen stays, asks for no other screen, and the page opens once.
func TestScreenWebKeyOnEveryScreen(t *testing.T) {
	opened := 0
	prev := screenWebOpen
	screenWebOpen = func() error { opened++; return nil }
	defer func() { screenWebOpen = prev }()
	for _, on := range screenOrder {
		if on == screenSessions {
			continue
		}
		opened = 0
		next, cmd := screenFixtures(t)[on].Update(screenKeyMsg(menuWebPageKey))
		if cmd == nil {
			t.Errorf("%s: ⇧W did nothing", on)
			continue
		}
		quit := isQuit(cmd) // runs the command
		if quit || screenAsked(t, next) != "" || opened != 1 {
			t.Errorf("%s: ⇧W quit %v, asked for %q, opened %d", on, quit, screenAsked(t, next), opened)
		}
	}
	// In a search box W is text.
	opened = 0
	m, _ := screenFixtures(t)[screenAll].Update(screenKeyMsg("/"))
	m, cmd := m.Update(screenKeyMsg(menuWebPageKey))
	if cmd != nil {
		cmd()
	}
	if opened != 0 || m.(launcherPopup).menu.query != menuWebPageKey {
		t.Errorf("W in the search box opened %d, search holds %q", opened, m.(launcherPopup).menu.query)
	}
}
