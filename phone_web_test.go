package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// phoneWebRequest is a signed-in request from a browser on this computer, with extra headers.
func phoneWebRequest(p *localPage, method, path, body string, header ...string) *httptest.ResponseRecorder {
	return phoneWebRequestAs(p, true, method, path, body, header...)
}

// phoneWebRequestAs signs in to decide (as ctrl-\ W does) or only to view (a link an agent made).
func phoneWebRequestAs(p *localPage, decide bool, method, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:"+p.port+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:50000"
	signin := httptest.NewRecorder()
	p.setCookieAs(signin, time.Time{}, decide)
	for _, c := range signin.Result().Cookies() {
		req.AddCookie(c)
	}
	req.Header.Set(localPageTokenHeader, p.headerToken())
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	return w
}

// The page's switches go through `ptln remote access on|off`: the stored list changes as the
// command changes it, the answer is what the command said, and the read says each state.
func TestPhoneWebSwitchesThroughTheCommand(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true // the machine's page, where a sign-in may decide or only view
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	state := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var got map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return got
	}
	if got := state(phoneWebRequest(p, "GET", "/api/phone", "")); got["loops"] != false || got["jobs"] != false || got["chat"] != false || got["paired"] != false {
		t.Fatal(got)
	}
	for _, id := range phoneWebSwitches {
		got := state(phoneWebRequest(p, "POST", "/api/phone/switch", `{"switch":"`+id+`","on":true}`))
		if got[id] != true || got["text"] != "Phone access on for "+id+"." || !slices.Contains(included(), id) {
			t.Fatal(id, got, included())
		}
	}
	got := state(phoneWebRequest(p, "POST", "/api/phone/switch", `{"switch":"jobs","on":false}`))
	if got["jobs"] != false || got["loops"] != true || !strings.HasPrefix(got["text"].(string), "Phone access off for jobs.") || slices.Contains(included(), "jobs") {
		t.Fatal(got, included())
	}
	// Only the three switches: a session id or anything else is not this route's.
	for _, body := range []string{`{"switch":"claude:abc","on":true}`, `{"switch":"","on":true}`, `{"switch":"loops","on":true,"extra":1}`} {
		if w := phoneWebRequest(p, "POST", "/api/phone/switch", body); w.Code != 400 {
			t.Error(body, w.Code, w.Body.String())
		}
	}
	// The command's own refusal comes back in its words and changes nothing.
	inside := remoteCommandInPhonePane
	t.Cleanup(func() { remoteCommandInPhonePane = inside })
	remoteCommandInPhonePane = func() bool { return true }
	before := included()
	if w := phoneWebRequest(p, "POST", "/api/phone/switch", `{"switch":"loops","on":false}`); w.Code != 409 || !strings.Contains(w.Body.String(), "running inside a pane the phone can use") || !slices.Equal(included(), before) {
		t.Fatal(w.Code, w.Body.String(), included())
	}
}

// A request passed on by a proxy, as the relay or anything forwarding for the phone would pass
// it, is refused before anything is read or changed; so is one without the page's token.
func TestPhoneWebRefusesTheRelayAndThePhone(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true // the machine's page, where a sign-in may decide or only view
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	for _, h := range [][]string{{"X-Forwarded-For", "203.0.113.9"}, {"Forwarded", "for=203.0.113.9"}, {"Via", "1.1 relay"}, {"Cf-Connecting-Ip", "203.0.113.9"}, {"X-Real-Ip", "203.0.113.9"}} {
		for _, path := range []string{"/api/phone", "/api/phone/switch"} {
			method := "GET"
			if path != "/api/phone" {
				method = "POST"
			}
			w := phoneWebRequest(p, method, path, `{"switch":"loops","on":true}`, h...)
			if w.Code != 403 || !strings.Contains(w.Body.String(), "only at this computer") || len(included()) != 0 {
				t.Fatal(h, path, w.Code, w.Body.String(), included())
			}
		}
	}
	// From another address: not a browser on this computer.
	req := httptest.NewRequest("POST", "http://127.0.0.1:"+p.port+"/api/phone/switch", strings.NewReader(`{"switch":"loops","on":true}`))
	req.AddCookie(&http.Cookie{Name: p.cookieName(), Value: p.cookie})
	req.Header.Set(localPageTokenHeader, p.headerToken())
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != 403 || len(included()) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	// The page's token is still asked for, as on every change.
	if w := controlTestRequest(p, "POST", "/api/phone/switch", `{"switch":"loops","on":true}`, false); w.Code != 403 || len(included()) != 0 {
		t.Fatal(w.Code)
	}
}

// A browser signed in with a link an agent could make sees the switches but cannot change them.
func TestPhoneWebViewOnlySignInCannotSwitch(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true // the machine's page, where a sign-in may decide or only view
	if w := phoneWebRequestAs(p, false, "GET", "/api/phone", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := phoneWebRequestAs(p, false, "POST", "/api/phone/switch", `{"switch":"loops","on":true}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "view but not decide") {
		t.Fatal(w.Code, w.Body.String())
	}
	if s, _ := loadSettings(); slices.Contains(s.RemoteIncluded, "loops") {
		t.Fatal("a view-only sign-in turned loops on")
	}
}
