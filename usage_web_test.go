package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// webFixture is a usage page being served, and a client that follows no redirects and keeps no
// cookies, so each request carries exactly what the test gives it.
type webFixture struct {
	t      *testing.T
	page   *localPage
	client *http.Client
	done   chan error
}

// newUsagePage is a per-run page with usage's routes: the sign-in a card's server has.
func newUsagePage() (*localPage, error) {
	page, err := newLocalPage()
	if err != nil {
		return nil, err
	}
	usageRoutes(page)
	return page, nil
}

func newWebFixture(t *testing.T) *webFixture { return newWebFixtureOf(t, false) }

// newWebFixtureOf serves the per-run page, or with machine the page the watcher serves, with the
// lasting sign-in, on a free port.
func newWebFixtureOf(t *testing.T, machine bool) *webFixture {
	t.Helper()
	page, err := (*localPage)(nil), error(nil)
	if machine {
		webTestPort(t)
		page, err = newWebPage(webByWatcher)
	} else {
		page, err = newUsagePage()
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &webFixture{t: t, page: page, done: make(chan error, 1),
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	go func() { w.done <- page.serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-w.done
	})
	return w
}

type webAsk struct {
	method, path, host, cookie, token, origin, body string
	timer                                           bool // as the page's own timer asks
}

func (w *webFixture) do(a webAsk) (*http.Response, string) {
	w.t.Helper()
	if a.method == "" {
		a.method = http.MethodGet
	}
	req, err := http.NewRequest(a.method, "http://127.0.0.1:"+w.page.port+a.path, strings.NewReader(a.body))
	if err != nil {
		w.t.Fatal(err)
	}
	if a.host != "" {
		req.Host = a.host
	}
	if a.cookie != "" {
		req.AddCookie(&http.Cookie{Name: w.page.cookieName(), Value: a.cookie})
	}
	if a.token != "" {
		req.Header.Set(localPageTokenHeader, a.token)
	}
	if a.origin != "" {
		req.Header.Set("Origin", a.origin)
	}
	if a.timer {
		req.Header.Set(localPageTimerHeader, "1")
	}
	res, err := w.client.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

// link is a sign-in link, as the command prints or opens it.
func (w *webFixture) link() string {
	w.t.Helper()
	if !w.page.machine {
		return w.page.address()
	}
	link, err := webLink(w.page.port, false)
	if err != nil {
		w.t.Fatal(err)
	}
	return link
}

// open exchanges a one-time token for the cookie, as the browser does on the printed address.
func (w *webFixture) open() (cookie string) { return w.openLink(w.link()) }

func (w *webFixture) openLink(link string) (cookie string) {
	w.t.Helper()
	u, _ := url.Parse(link)
	res, body := w.do(webAsk{path: "/?" + u.RawQuery})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" || len(res.Cookies()) != 1 {
		w.t.Fatalf("exchange: %d %q, cookies %v", res.StatusCode, body, res.Cookies())
	}
	c := res.Cookies()[0]
	if c.Name != w.page.cookieName() || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || (!w.page.machine && !strings.HasSuffix(c.Name, w.page.port)) {
		w.t.Fatalf("cookie = %+v", c)
	}
	return c.Value
}

func TestUsageWebServesOnlyLocally(t *testing.T) {
	t.Run("who may ask, and what is refused", func(t *testing.T) { usageWebAccess(t, false) })
	t.Run("who may ask, and what is refused, on the page the watcher serves", func(t *testing.T) { usageWebAccess(t, true) })
	t.Run("the embedded files make no outside request", usageWebNoOutsideRequest)
	t.Run("the page's own timer does not keep the server up", usageWebTimerDoesNotHoldTheServer)
	t.Run("--no-open opens nothing, and the server exits when idle or interrupted", usageWebNoOpenAndIdleExit)
}

func usageWebAccess(t *testing.T, machine bool) {
	f := newUsageFixture(t)
	f.seed()
	var switched []string
	prev := usageSwitchSession
	t.Cleanup(func() { usageSwitchSession = prev })
	usageSwitchSession = func(engine, session string) error {
		switched = append(switched, engine+" "+session)
		if session == "sess-closed" {
			return errUsageSessionNotOpen
		}
		return nil
	}
	w := newWebFixtureOf(t, machine)
	refused := func(what string, a webAsk, status int) {
		t.Helper()
		res, body := w.do(a)
		if res.StatusCode != status {
			t.Errorf("%s: status %d, want %d (%q)", what, res.StatusCode, status, body)
		}
		// The only page a refusal may be is the sign-in page, which holds nothing (web_signin.go).
		if strings.Contains(body, `"rows"`) || (strings.Contains(body, "<html") && body != webSignInPage) || len(res.Cookies()) != 0 {
			t.Errorf("%s: the refusal carried content: %q, cookies %v", what, body, res.Cookies())
		}
		if res.Header.Get("Content-Security-Policy") != localPagePolicy {
			t.Errorf("%s: no Content-Security-Policy on the refusal", what)
		}
	}

	// The listener is on loopback and nothing else.
	addr := w.page.ln.Addr().(*net.TCPAddr)
	if !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || !addr.IP.IsLoopback() {
		t.Fatalf("listening on %v", addr)
	}
	link := w.link()
	if !strings.HasPrefix(link, "http://127.0.0.1:"+w.page.port+"/?token=") {
		t.Fatalf("address = %s", link)
	}

	// Before the exchange: nothing without the token, nothing with a wrong one, nothing under another Host.
	token := strings.SplitN(link, "token=", 2)[1]
	refused("the page without a token", webAsk{path: "/"}, http.StatusForbidden)
	refused("a static file without a cookie", webAsk{path: "/static/page.js"}, http.StatusForbidden)
	refused("the API without a cookie", webAsk{path: "/api/usage"}, http.StatusForbidden)
	refused("the session token without a cookie", webAsk{path: "/api/session"}, http.StatusForbidden)
	refused("a wrong token", webAsk{path: "/?token=" + strings.Repeat("0", len(token))}, http.StatusForbidden)
	refused("the API with the one-time token as its cookie", webAsk{path: "/api/usage", cookie: token}, http.StatusForbidden)
	refused("the right token under a foreign Host", webAsk{path: "/?token=" + token, host: "attacker.example:" + w.page.port}, http.StatusForbidden)
	refused("the right token under another port", webAsk{path: "/?token=" + token, host: "127.0.0.1:1"}, http.StatusForbidden)

	// A HEAD (a link preview, a prefetch) does not exchange the token and does not use it up.
	refused("a HEAD with the token", webAsk{method: http.MethodHead, path: "/?token=" + token}, http.StatusMethodNotAllowed)
	refused("a POST with the token", webAsk{method: http.MethodPost, path: "/?token=" + token}, http.StatusMethodNotAllowed)

	// The wrong attempts did not use the token up; the exchange works once and only once.
	cookie := w.openLink(link)
	refused("the one-time token a second time", webAsk{path: "/?token=" + token}, http.StatusForbidden)

	// Whoever holds the cookie can open the printed address again, and gets the page.
	for _, again := range []string{token, strings.Repeat("0", len(token))} {
		res, body := w.do(webAsk{path: "/?token=" + again, cookie: cookie})
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" || len(res.Cookies()) != 0 {
			t.Errorf("the address again, with the cookie: %d %q", res.StatusCode, body)
		}
	}

	// With the cookie: the page, its files and the API, under either loopback name and no other.
	for _, host := range []string{"", "localhost:" + w.page.port} {
		res, body := w.do(webAsk{path: "/api/usage?by=model", cookie: cookie, host: host})
		if res.StatusCode != http.StatusOK || !strings.Contains(body, `"acme/secure-large"`) {
			t.Errorf("API under host %q: %d %q", host, res.StatusCode, body)
		}
	}
	res, body := w.do(webAsk{path: "/", cookie: cookie})
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "<title>Partyline · Usage</title>") || res.Header.Get("Content-Security-Policy") != localPagePolicy {
		t.Errorf("page: %d, CSP %q", res.StatusCode, res.Header.Get("Content-Security-Policy"))
	}
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(localPagePolicy, want) {
			t.Errorf("the policy lacks %q", want)
		}
	}
	if strings.Contains(localPagePolicy, "http") || strings.Contains(localPagePolicy, "*") || strings.Contains(localPagePolicy, "unsafe") {
		t.Errorf("the policy allows more than the page's own origin: %s", localPagePolicy)
	}
	if res, _ := w.do(webAsk{path: "/static/page.js", cookie: cookie}); res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("script: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	refused("the API under a foreign Host, with the cookie", webAsk{path: "/api/usage", cookie: cookie, host: "attacker.example"}, http.StatusForbidden)
	refused("the API with a wrong cookie", webAsk{path: "/api/usage", cookie: strings.Repeat("0", len(cookie))}, http.StatusForbidden)
	refused("an unknown setting", webAsk{path: "/api/usage?colour=red", cookie: cookie}, http.StatusBadRequest)
	refused("a write to the read-only API", webAsk{method: http.MethodPost, path: "/api/usage", cookie: cookie}, http.StatusMethodNotAllowed)
	refused("a file outside the page", webAsk{path: "/static/../localpage.go", cookie: cookie}, http.StatusNotFound)

	// The one state-changing request needs the cookie and the page's token in a header.
	_, body = w.do(webAsk{path: "/api/session", cookie: cookie})
	var session struct{ Token string }
	if json.Unmarshal([]byte(body), &session) != nil || session.Token == "" || session.Token == token || session.Token == cookie {
		t.Fatalf("session = %q", body)
	}
	ask := `{"engine":"claude","session":"sess-a"}`
	refused("switch without the header token", webAsk{method: http.MethodPost, path: "/api/switch", cookie: cookie, body: ask}, http.StatusForbidden)
	refused("switch with a wrong header token", webAsk{method: http.MethodPost, path: "/api/switch", cookie: cookie, token: token, body: ask}, http.StatusForbidden)
	refused("switch without the cookie", webAsk{method: http.MethodPost, path: "/api/switch", token: session.Token, body: ask}, http.StatusForbidden)
	refused("switch from another origin", webAsk{method: http.MethodPost, path: "/api/switch", cookie: cookie, token: session.Token, origin: "http://attacker.example", body: ask}, http.StatusForbidden)
	refused("switch as a GET", webAsk{path: "/api/switch", cookie: cookie, token: session.Token}, http.StatusMethodNotAllowed)
	if len(switched) != 0 {
		t.Fatalf("a refused request switched sessions: %v", switched)
	}
	if res, body := w.do(webAsk{method: http.MethodPost, path: "/api/switch", cookie: cookie, token: session.Token, origin: "http://127.0.0.1:" + w.page.port, body: ask}); res.StatusCode != http.StatusNoContent || len(switched) != 1 || switched[0] != "claude sess-a" {
		t.Errorf("switch: %d %q, switched %v", res.StatusCode, body, switched)
	}
	refused("switch to a session that is not open", webAsk{method: http.MethodPost, path: "/api/switch", cookie: cookie, token: session.Token, body: `{"engine":"claude","session":"sess-closed"}`}, http.StatusNotFound)
}

// usageWebTimerDoesNotHoldTheServer: a tab left open refreshes itself on a timer; only what a
// person does counts as use.
func usageWebTimerDoesNotHoldTheServer(t *testing.T) {
	f := newUsageFixture(t)
	f.seed()
	prev := localPageIdle
	t.Cleanup(func() { localPageIdle = prev })
	localPageIdle = 400 * time.Millisecond
	for _, c := range []struct {
		name   string
		timer  bool
		exited bool
	}{{"the page's own timer", true, true}, {"a person using the page", false, false}} {
		w := newWebFixture(t)
		cookie := w.open()
		exited := false
		for start := time.Now(); time.Since(start) < 4*localPageIdle && !exited; time.Sleep(40 * time.Millisecond) {
			select {
			case err := <-w.done:
				w.done <- err // for the fixture's cleanup
				exited = true
			default:
				if res, _ := w.do(webAsk{path: "/api/session", cookie: cookie, timer: c.timer}); res.StatusCode != http.StatusOK {
					t.Fatalf("%s: %d", c.name, res.StatusCode)
				}
			}
		}
		if exited != c.exited {
			t.Errorf("%s: the server exited = %v, want %v", c.name, exited, c.exited)
		}
	}
}

func usageWebNoOutsideRequest(t *testing.T) {
	block := regexp.MustCompile(`(?s)/\*.*?\*/|<!--.*?-->`)
	line := regexp.MustCompile(`(?m)^\s*//.*$`)
	n := 0
	read := map[string]bool{}
	err := fs.WalkDir(localPageFiles, "localpage", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		read[path] = true
		b, err := localPageFiles.ReadFile(path)
		if err != nil {
			return err
		}
		text := line.ReplaceAllString(block.ReplaceAllString(string(b), ""), "")
		// The SVG namespace identifies the format and loads no resource.
		if path == "localpage/favicon.svg" {
			text = strings.TrimPrefix(text, `<svg xmlns="http://www.w3.org/2000/svg"`)
		}
		for _, bad := range []string{"http://", "https://", "//cdn", "@import", "url("} {
			if i := strings.Index(strings.ToLower(text), bad); i >= 0 {
				t.Errorf("%s refers outside the page: %q", path, text[max(0, i-30):min(len(text), i+50)])
			}
		}
		return nil
	})
	if err != nil || n < 3 {
		t.Fatalf("read %d embedded files, err %v", n, err)
	}
	// The card's host page, frame bridge and stylesheets are embedded files like the rest, and
	// the validator's test (its name starts with an underscore) is not embedded at all.
	for _, name := range []string{"host.html", "host.js", "host.css", "validate.js", "bridge.js", "card.css"} {
		if !read["localpage/card/"+name] {
			t.Errorf("localpage/card/%s was not read", name)
		}
	}
	for path := range read {
		if strings.Contains(path, "/_") || strings.HasSuffix(path, ".mjs") {
			t.Errorf("%s is embedded", path)
		}
	}
	// The check itself: a reference outside a comment is caught, one inside is not.
	if text := line.ReplaceAllString(block.ReplaceAllString("a /* https://x */ b\n  // https://y\nfetch('https://z')", ""), ""); strings.Count(text, "https://") != 1 {
		t.Errorf("comment stripping left %q", text)
	}
}

func usageWebNoOpenAndIdleExit(t *testing.T) {
	newUsageFixture(t)
	prevIdle, prevOpen := localPageIdle, usageOpen
	t.Cleanup(func() { localPageIdle, usageOpen = prevIdle, prevOpen })
	localPageIdle = 150 * time.Millisecond
	var opened atomic.Int32
	usageOpen = func(string) { opened.Add(1) }
	var out bytes.Buffer
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- usageWebRun(context.Background(), &out, false) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not exit when idle")
	}
	if time.Since(start) < localPageIdle {
		t.Errorf("exited after %s, before the idle time", time.Since(start))
	}
	if opened.Load() != 0 || !regexp.MustCompile(`Usage page: http://127\.0\.0\.1:\d+/\?token=[0-9a-f]{64}\n`).MatchString(out.String()) {
		t.Errorf("--no-open opened %d and printed %q", opened.Load(), out.String())
	}
	// Without --no-open the address is opened; interrupting the command stops the server.
	localPageIdle = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	go func() { done <- usageWebRun(ctx, io.Discard, true) }()
	for i := 0; opened.Load() == 0 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil || opened.Load() != 1 {
			t.Errorf("err %v, opened %d", err, opened.Load())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop when the command was interrupted")
	}
}
