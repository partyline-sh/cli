package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// webDecideCall is what a fake decision function was called with, and how it was confirmed.
type webDecideCall struct{ what, method, session string }

// webDecidePage is the machine's page with the waiting and decision routes, over fake decision
// functions that record their calls, in a temp HOME.
func webDecidePage(t *testing.T) (*localPage, *[]webDecideCall) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := newLocalPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	p.machine = true
	loopDecideRoutes(p)
	calls := &[]webDecideCall{}
	record := func(what string) error {
		*calls = append(*calls, webDecideCall{what, gateConfirmMethod, gateWebSession})
		return nil
	}
	oldActs, oldCode, oldNow := webGateActions, webGateCode, webNow
	t.Cleanup(func() { webGateActions, webGateCode, webNow = oldActs, oldCode, oldNow })
	webGateActions = func() gateActions {
		return gateActions{tab: func(*loopRun) string { return "tab 12 claude" },
			approve: func(r *loopRun) error { return record("approve " + r.ID + " rev " + itoa(r.Revision)) },
			decide:  func(r *loopRun, f, d string) error { return record(d + " " + r.ID + " " + f) },
			stop:    func(r *loopRun) error { return record("stop " + r.ID) },
			reverse: func(r *loopRun, which string) (string, error) { return which, record("reverse " + r.ID + " " + which) }}
	}
	webGateCode = func() string { return "4821" }
	return p, calls
}

// webCookie is a sign-in to p that may decide, or only view.
func webCookie(t *testing.T, p *localPage, decide bool) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	if !p.setCookieAs(rec, time.Time{}, decide) {
		t.Fatal("sign-in failed")
	}
	return rec.Result().Cookies()[0]
}

// webCall makes a request from this machine's loopback, as the browser does.
func webCall(p *localPage, c *http.Cookie, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:"+p.port+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	if c != nil {
		r.AddCookie(c)
	}
	if method == "POST" {
		r.Header.Set(localPageTokenHeader, p.headerToken())
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

// The route answers with the popup's own screen for each waiting item: the same heading, sections
// and choices, from the same function.
func TestLoopsWaitingRoute(t *testing.T) {
	p, _ := webDecidePage(t)
	approve := gateFixtureRun(t, "a1a1a1", loopAwaiting, 0)
	dispute := gateFixtureDispute(t, "d1d1d1", 2)
	w := webCall(p, webCookie(t, p, true), "GET", "/api/loops/waiting", "")
	if w.Code != 200 {
		t.Fatalf("waiting: %d %s", w.Code, w.Body)
	}
	var got struct {
		Decide bool              `json:"decide"`
		Items  []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !got.Decide || len(got.Items) != 2 {
		t.Fatalf("waiting: %v %s", err, w.Body)
	}
	byRun := map[string]gateScreen{}
	for _, raw := range got.Items {
		var s gateScreen
		_ = json.Unmarshal(raw, &s)
		byRun[s.Run] = s
	}
	for _, r := range []*loopRun{approve, dispute} {
		want := *gateInfoFor(r, "tab 12 claude").screen
		g := byRun[r.ID]
		if g.Heading != want.Heading || !reflect.DeepEqual(g.Sections, want.Sections) || !reflect.DeepEqual(jsonOf(g.Choices), jsonOf(want.Choices)) {
			t.Errorf("%s: the page's screen differs from the popup's:\n%+v\n%+v", r.ID, g, want)
		}
	}
	if !strings.Contains(w.Body.String(), "$ go test ./...") || !strings.Contains(w.Body.String(), "the builder suggests this") {
		t.Errorf("waiting lacks the checks or the suggestion: %s", w.Body)
	}
	// A view-only sign-in sees the same items, told how to decide.
	w = webCall(p, webCookie(t, p, false), "GET", "/api/loops/waiting", "")
	if !strings.Contains(w.Body.String(), `"decide":false`) || !strings.Contains(w.Body.String(), `"note":"Sign in with ctrl-\\ W to decide here"`) || !strings.Contains(w.Body.String(), "a1a1a1") {
		t.Errorf("view-only waiting: %s", w.Body)
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// A browser signed in with an agent's link is refused server-side, whatever its page does; so is a
// request through a proxy (the relay, a phone) or from off this machine.
func TestLoopsDecideRefusals(t *testing.T) {
	p, calls := webDecidePage(t)
	gateFixtureRun(t, "a1a1a1", loopAwaiting, 0)
	ask := `{"loop":"a1a1a1","choice":"approve","finding":"","revision":1}`
	view := webCookie(t, p, false)
	for _, path := range []string{"/api/loops/code", "/api/loops/decide"} {
		body := ask
		if path == "/api/loops/decide" {
			body = `{"loop":"a1a1a1","choice":"approve","finding":"","code":"4821"}`
		}
		if w := webCall(p, view, "POST", path, body); w.Code != 403 || !strings.Contains(w.Body.String(), webDecideNote) {
			t.Errorf("view-only %s: %d %s", path, w.Code, w.Body)
		}
	}
	decide := webCookie(t, p, true)
	for _, h := range [][]string{{"X-Forwarded-For", "203.0.113.9"}, {"Forwarded", "for=203.0.113.9"}, {"Via", "1.1 relay"}} {
		if w := webCall(p, decide, "POST", "/api/loops/code", ask, h...); w.Code != 403 || !strings.Contains(w.Body.String(), "relay") {
			t.Errorf("through %s: %d %s", h[0], w.Code, w.Body)
		}
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:"+p.port+"/api/loops/code", strings.NewReader(ask))
	r.RemoteAddr = "192.0.2.7:4000"
	r.AddCookie(decide)
	r.Header.Set(localPageTokenHeader, p.headerToken())
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("from off the machine: %d", w.Code)
	}
	// Reject needs a note and stays in the popup; a revision the page did not show is refused.
	if w := webCall(p, decide, "POST", "/api/loops/code", `{"loop":"a1a1a1","choice":"reject","finding":"","revision":1}`); w.Code != 409 {
		t.Errorf("reject from the page: %d %s", w.Code, w.Body)
	}
	if w := webCall(p, decide, "POST", "/api/loops/code", `{"loop":"a1a1a1","choice":"approve","finding":"","revision":2}`); w.Code != 409 || !strings.Contains(w.Body.String(), "brief changed") {
		t.Errorf("a stale revision: %d %s", w.Code, w.Body)
	}
	if len(*calls) != 0 {
		t.Errorf("a refused request decided: %v", *calls)
	}
}

// Wrong codes count toward the popup's lockout for the loop, and lock it after the popup's limit.
func TestLoopsDecideWrongCodesLock(t *testing.T) {
	p, calls := webDecidePage(t)
	gateFixtureRun(t, "a1a1a1", loopAwaiting, 0)
	c := webCookie(t, p, true)
	for i := 1; i <= gateMaxMisses; i++ {
		if w := webCall(p, c, "POST", "/api/loops/code", `{"loop":"a1a1a1","choice":"approve","finding":"","revision":1}`); w.Code != 200 {
			t.Fatalf("code %d: %d %s", i, w.Code, w.Body)
		}
		w := webCall(p, c, "POST", "/api/loops/decide", `{"loop":"a1a1a1","choice":"approve","finding":"","code":"0000"}`)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "did not match") {
			t.Fatalf("wrong code %d: %d %s", i, w.Code, w.Body)
		}
		if len(gateMisses("a1a1a1")) != i {
			t.Errorf("after %d wrong codes the popup's count is %d", i, len(gateMisses("a1a1a1")))
		}
		if i == gateMaxMisses && !strings.Contains(w.Body.String(), "Too many wrong codes") {
			t.Errorf("the last wrong code did not say the loop is locked: %s", w.Body)
		}
	}
	if w := webCall(p, c, "POST", "/api/loops/code", `{"loop":"a1a1a1","choice":"approve","finding":"","revision":1}`); w.Code != 429 || !strings.Contains(w.Body.String(), "try again in") {
		t.Errorf("a locked loop issued a code: %d %s", w.Code, w.Body)
	}
	if len(*calls) != 0 {
		t.Errorf("decided with wrong codes: %v", *calls)
	}
}

// A code works once, within its two minutes, for the decision it was issued for.
func TestLoopsDecideExpiredAndReusedCodes(t *testing.T) {
	p, calls := webDecidePage(t)
	gateFixtureDispute(t, "d1d1d1", 2)
	c := webCookie(t, p, true)
	ask := `{"loop":"d1d1d1","choice":"dismiss","finding":"F2-1","revision":1}`
	decide := `{"loop":"d1d1d1","choice":"dismiss","finding":"F2-1","code":"4821"}`
	webCall(p, c, "POST", "/api/loops/code", ask)
	start := time.Now()
	webNow = func() time.Time { return start.Add(webCodeLife + time.Second) }
	if w := webCall(p, c, "POST", "/api/loops/decide", decide); w.Code != 409 || !strings.Contains(w.Body.String(), "expired") {
		t.Errorf("an expired code: %d %s", w.Code, w.Body)
	}
	webNow = time.Now
	webCall(p, c, "POST", "/api/loops/code", ask)
	// Issued for dismiss: it does not confirm fix.
	if w := webCall(p, c, "POST", "/api/loops/decide", `{"loop":"d1d1d1","choice":"fix","finding":"F2-1","code":"4821"}`); w.Code != 409 {
		t.Errorf("a code for dismiss confirmed fix: %d %s", w.Code, w.Body)
	}
	if w := webCall(p, c, "POST", "/api/loops/decide", decide); w.Code != 200 {
		t.Fatalf("the right code: %d %s", w.Code, w.Body)
	}
	if w := webCall(p, c, "POST", "/api/loops/decide", decide); w.Code != 409 || !strings.Contains(w.Body.String(), "No code is waiting") {
		t.Errorf("a code used twice: %d %s", w.Code, w.Body)
	}
	if len(*calls) != 1 {
		t.Errorf("decisions made: %v", *calls)
	}
}

// The right code calls the popup's decision function with the popup's arguments, recording the
// method "web" and the sign-in that decided.
func TestLoopsDecideRightCodeActsAsThePopup(t *testing.T) {
	if reflect.ValueOf(webGateActions).Pointer() != reflect.ValueOf(gateLiveActions).Pointer() {
		t.Fatal("the page does not use the popup's decision functions")
	}
	p, calls := webDecidePage(t)
	gateFixtureRun(t, "a1a1a1", loopAwaiting, 0)
	gateFixtureDispute(t, "d1d1d1", 2)
	c := webCookie(t, p, true)
	session := webCallSession(t, p, c)
	for _, tc := range []struct{ ask, decide, want, done string }{
		{`{"loop":"a1a1a1","choice":"approve","finding":"","revision":1}`, `{"loop":"a1a1a1","choice":"approve","finding":"","code":"4821"}`, "approve a1a1a1 rev 1", "approved loop a1a1a1"},
		{`{"loop":"d1d1d1","choice":"fix","finding":"F2-1","revision":1}`, `{"loop":"d1d1d1","choice":"fix","finding":"F2-1","code":"4821"}`, "fix d1d1d1 F2-1", "fix loop d1d1d1"},
		{`{"loop":"d1d1d1","choice":"stop","finding":"F2-1","revision":1}`, `{"loop":"d1d1d1","choice":"stop","finding":"F2-1","code":"4821"}`, "stop d1d1d1", "stopped loop d1d1d1"},
	} {
		*calls = nil
		w := webCall(p, c, "POST", "/api/loops/code", tc.ask)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"4821"`) {
			t.Fatalf("code: %d %s", w.Code, w.Body)
		}
		w = webCall(p, c, "POST", "/api/loops/decide", tc.decide)
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.done) {
			t.Fatalf("decide: %d %s", w.Code, w.Body)
		}
		if len(*calls) != 1 || (*calls)[0] != (webDecideCall{tc.want, "web", session}) {
			t.Errorf("calls %+v, want %q by web from %s", *calls, tc.want, session)
		}
	}
	if gateConfirmMethod != "none" || gateWebSession != "" {
		t.Errorf("the method outlived the decision: %q %q", gateConfirmMethod, gateWebSession)
	}
}

func webCallSession(t *testing.T, p *localPage, c *http.Cookie) string {
	t.Helper()
	r := httptest.NewRequest("GET", "http://127.0.0.1:"+p.port+"/", nil)
	r.AddCookie(c)
	s := p.webSession(r)
	if !s.decide || s.id == "" {
		t.Fatalf("session %+v", s)
	}
	return s.id
}

// A sign-in link minted below an engine signs a browser in to view only; one minted outside an
// engine may decide, and upgrades a browser already signed in to view.
func TestWebSignInMintedBelowAnEngineIsViewOnly(t *testing.T) {
	p, _ := webDecidePage(t)
	old := engineAncestor
	t.Cleanup(func() { engineAncestor = old })
	signIn := func(engine bool, have *http.Cookie) *http.Cookie {
		t.Helper()
		engineAncestor = func() (int, string) { return 0, "" }
		if engine {
			engineAncestor = func() (int, string) { return os.Getpid(), "claude" }
		}
		token, err := mintLocalPageToken()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(localPageTokensDir(), localPageTokenHash(token)))
		if want := map[bool]string{true: "view\n", false: "decide\n"}[engine]; string(b) != want {
			t.Errorf("token file %q, want %q", b, want)
		}
		w := webCall(p, have, "GET", "/?token="+token, "")
		if w.Code != http.StatusSeeOther {
			t.Fatalf("sign-in: %d %s", w.Code, w.Body)
		}
		if cs := w.Result().Cookies(); len(cs) > 0 {
			return cs[0]
		}
		return have
	}
	agent := signIn(true, nil)
	if w := webCall(p, agent, "POST", "/api/loops/code", `{"loop":"a1a1a1","choice":"approve","finding":"","revision":1}`); w.Code != 403 {
		t.Errorf("an agent-minted sign-in reached the decision: %d", w.Code)
	}
	if w := webCall(p, agent, "GET", "/api/loops/waiting", ""); !strings.Contains(w.Body.String(), `"decide":false`) {
		t.Errorf("an agent-minted sign-in may decide: %s", w.Body)
	}
	// Another agent link opened in that browser leaves it view only; ctrl-\ W's link upgrades it.
	if again := signIn(true, agent); again != agent {
		t.Error("an agent's link reissued the cookie")
	}
	person := signIn(false, agent)
	if w := webCall(p, person, "GET", "/api/loops/waiting", ""); !strings.Contains(w.Body.String(), `"decide":true`) {
		t.Errorf("the person's link did not let the browser decide: %s", w.Body)
	}
	// A cookie's flag is under its signature: a view-only cookie edited to decide is refused.
	parts := strings.Split(agent.Value, ".")
	forged := &http.Cookie{Name: agent.Name, Value: parts[0] + "." + parts[1] + ".d." + parts[2]}
	if w := webCall(p, forged, "GET", "/api/loops/waiting", ""); w.Code != 403 {
		t.Errorf("an edited cookie was let in: %d", w.Code)
	}
}
