package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The web page's view of what sessions started, and its stops. Only the test's own children are
// signalled; the process table is a fixture.

// procWebPost is a signed POST from this machine's own browser, with the request changed by tweak.
func procWebPost(p *localPage, body string, tweak func(r *httptest.ResponseRecorder, req *http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "http://127.0.0.1:"+p.port+"/api/processes/stop", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:50000"
	signin := httptest.NewRecorder()
	p.setCookieAs(signin, time.Time{}, true) // signed in with ctrl-\ W: may decide
	for _, c := range signin.Result().Cookies() {
		req.AddCookie(c)
	}
	req.Header.Set(localPageTokenHeader, p.headerToken())
	w := httptest.NewRecorder()
	if tweak != nil {
		tweak(w, req)
	}
	p.ServeHTTP(w, req)
	return w
}

func procWebFixture(t *testing.T) *localPage {
	t.Helper()
	p := fixtureControl(t)
	st := stopState()
	st.At = time.Now() // fresh: a page load reads it without scanning
	st.Sessions[0].Engine = "claude"
	st.Sessions[0].Entries = append(st.Sessions[0].Entries, procEntry{Container: "beef5678beef5678", Name: "cache", Image: "redis:7", Match: procStartedHere, Ports: []int{6379}})
	if err := procSave(st); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProcWebListsSessions(t *testing.T) {
	p := procWebFixture(t)
	w := controlTestRequest(p, "GET", "/api/processes", "", true)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var got struct {
		Sessions []struct {
			ID, Name, Engine, State string
			Stop, Matched           int
			Entries                 []procEntry
		}
		Summary string
		Left    int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].Name != "docs" || got.Sessions[0].Engine != "claude" || got.Sessions[0].Stop != 2 || got.Sessions[0].Matched != 1 {
		t.Fatalf("sessions: %s", w.Body.String())
	}
	entries := got.Sessions[0].Entries
	if entries[1].Match != procByFolder || entries[2].Container != "beef5678beef5678" {
		t.Errorf("entries: %+v", entries)
	}
	if got.Summary != "2 processes and 1 container for 1 session · 0 MB" || got.Left != 3 {
		t.Errorf("summary %q left %d", got.Summary, got.Left)
	}
	if w := controlTestRequest(p, "GET", "/api/processes", "", false); w.Code != 403 {
		t.Errorf("unsigned: %d", w.Code)
	}
	for _, page := range []string{"/sessions", "/sessions/left"} {
		if w := controlTestRequest(p, "GET", page, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "control.js") {
			t.Errorf("%s: %d", page, w.Code)
		}
	}
}

func TestProcWebListsLeftRunning(t *testing.T) {
	p := procWebFixture(t)
	w := controlTestRequest(p, "GET", "/api/processes/left", "", true)
	var got struct {
		Sessions []struct {
			Name, State string
			Closed      time.Time
			Entries     []procEntry
		}
		Before []procEntry
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("%d %v %s", w.Code, err, w.Body.String())
	}
	if len(got.Sessions) != 1 || got.Sessions[0].State != "closed" || got.Sessions[0].Closed.IsZero() || len(got.Sessions[0].Entries) != 3 {
		t.Fatalf("left: %s", w.Body.String())
	}
	if got.Sessions[0].Entries[2].Container != "cafe1234" || got.Sessions[0].Entries[2].Match != procByCompose {
		t.Errorf("compose container: %+v", got.Sessions[0].Entries[2])
	}
	if len(got.Before) != 1 || got.Before[0].PID != 4242 {
		t.Errorf("before: %+v", got.Before)
	}
}

func stopBody(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }

func TestProcWebStopsWithTheShownIdentity(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true // the machine's page, where a sign-in may decide or only view
	_, kids := psStopFixture(t)
	stale := fmt.Sprintf(`{"pid":%d,"start":"2001-01-01T00:00:00Z"}`, kids[1].pid)
	ok := fmt.Sprintf(`{"pid":%d,"start":%q}`, kids[0].pid, kids[0].start)
	w := procWebPost(p, stopBody(ok, stale, `{"container":"0000aaaa"}`), nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	kids[0].waitExit(t)
	var got struct {
		Lines   []string
		Freed   string
		Refused int
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.Refused != 2 || len(got.Lines) != 1 || !strings.Contains(got.Lines[0], "(SIGTERM)") || !strings.HasPrefix(got.Freed, "Freed 10 MB") {
		t.Fatalf("result: %s", w.Body.String())
	}
	time.Sleep(100 * time.Millisecond)
	if kids[1].exited() {
		t.Fatal("a stale start time was stopped")
	}
}

func TestProcWebStopRefusesRelayAndPhone(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true // the machine's page, where a sign-in may decide or only view
	_, kids := psStopFixture(t)
	body := stopBody(fmt.Sprintf(`{"pid":%d,"start":%q}`, kids[0].pid, kids[0].start))
	cases := map[string]func(*httptest.ResponseRecorder, *http.Request){
		"relay header":   func(_ *httptest.ResponseRecorder, r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") },
		"forwarded":      func(_ *httptest.ResponseRecorder, r *http.Request) { r.Header.Set("Forwarded", "for=203.0.113.9") },
		"via":            func(_ *httptest.ResponseRecorder, r *http.Request) { r.Header.Set("Via", "1.1 relay") },
		"not loopback":   func(_ *httptest.ResponseRecorder, r *http.Request) { r.RemoteAddr = "192.0.2.7:4000" },
		"without token":  func(_ *httptest.ResponseRecorder, r *http.Request) { r.Header.Del(localPageTokenHeader) },
		"another origin": func(_ *httptest.ResponseRecorder, r *http.Request) { r.Header.Set("Origin", "https://example.com") },
	}
	for name, tweak := range cases {
		if w := procWebPost(p, body, tweak); w.Code != 403 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	for _, bad := range []string{`{"items":[]}`, stopBody(`{"pid":5}`), stopBody(`{"pid":5,"start":"x","container":"y"}`), `{"items":[],"extra":1}`} {
		if w := procWebPost(p, bad, nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if kids[0].exited() {
		t.Fatal("a refused request stopped something")
	}
}

// A browser signed in with a link an agent could make cannot stop anything.
func TestProcWebViewOnlySignInCannotStop(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true
	w := procWebPost(p, `{"items":[{"pid":5,"start":"x"}]}`, func(_ *httptest.ResponseRecorder, r *http.Request) {
		signin := httptest.NewRecorder()
		p.setCookieAs(signin, time.Time{}, false)
		r.Header.Del("Cookie")
		for _, c := range signin.Result().Cookies() {
			r.AddCookie(c)
		}
	})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "view but not decide") {
		t.Fatal(w.Code, w.Body.String())
	}
}
