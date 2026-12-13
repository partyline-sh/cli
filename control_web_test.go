package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func fixtureControl(t *testing.T) *localPage {
	t.Helper()
	newUsageFixture(t)
	p, err := newLocalPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	oldBoard, oldJobs := boardRows, controlJobRows
	t.Cleanup(func() { boardRows = oldBoard; controlJobRows = oldJobs })
	boardRows = func(now time.Time) []tabRow {
		return []tabRow{{Section: tabNeedsYou, RunID: "123456", Title: "Review worker layout", Detail: "Choose a layout"}, {Section: tabInReview, RunID: "abcdef", Title: "Testing browser support"}}
	}
	controlJobRows = func() ([]jobRow, error) {
		var row jobRow
		row.Def.Job.Name = "Example job"
		row.Approved = true
		row.Last = &jobs.Run{ID: "sample", State: jobs.Succeeded, Reason: "never export raw result", Started: time.Now()}
		return []jobRow{row}, nil
	}
	usageRoutes(p)
	return p
}
func controlTestRequest(p *localPage, method, path, body string, auth bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:"+p.port+path, strings.NewReader(body))
	if auth {
		req.AddCookie(&http.Cookie{Name: p.cookieName(), Value: p.cookie})
		req.Header.Set(localPageTokenHeader, p.token)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	return w
}
func TestControlRoutes(t *testing.T) {
	p := fixtureControl(t)
	for _, route := range []string{"/overview", "/jobs", "/machines", "/settings", "/previews", "/api/overview", "/api/jobs", "/api/machines", "/api/settings", "/api/accounts", "/api/previews", "/api/health"} {
		if w := controlTestRequest(p, "GET", route, "", false); w.Code != 403 {
			t.Errorf("%s unsigned %d", route, w.Code)
		}
		w := controlTestRequest(p, "GET", route, "", true)
		if w.Code != 200 || strings.Contains(w.Body.String(), "never export raw result") {
			t.Errorf("%s %d %s", route, w.Code, w.Body.String())
		}
	}
	for _, page := range []string{"overview", "board", "https://external.invalid/"} {
		w := controlTestRequest(p, "GET", "/?token=already&to="+page, "", true)
		want := "/" + page
		if strings.HasPrefix(page, "https") {
			want = "/"
		}
		if w.Header().Get("Location") != want {
			t.Error("bad landing", w.Header())
		}
	}
}
func TestControlSettingsConflict(t *testing.T) {
	p := fixtureControl(t)
	s := loopSettings{RemoteIncluded: []string{"private-test"}}
	if err := writeSettings(s); err != nil {
		t.Fatal(err)
	}
	got := controlTestRequest(p, "GET", "/api/settings", "", true)
	if strings.Contains(got.Body.String(), "private-test") {
		t.Fatal("leaked setting")
	}
	body := fmt.Sprintf(`{"revision":%q,"changes":{"preview_surface":"web","floor":"20"},"preview":true}`, controlRevision(s))
	run := func(want int) {
		t.Helper()
		w := controlTestRequest(p, "POST", "/api/settings/update", body, true)
		if w.Code != want {
			t.Fatalf("status %d %s", w.Code, w.Body.String())
		}
	}
	run(200)
	if after, _ := loadSettings(); after.PreviewSurface != "" {
		t.Fatal("preview changed settings")
	}
	body = strings.Replace(body, "true", "false", 1)
	run(200)
	run(409)
	after, _ := loadSettings()
	if after.PreviewSurface != "web" || len(after.RemoteIncluded) != 1 || *after.UsageAutoMinLeft != 20 {
		t.Fatal("settings not preserved")
	}
}
func TestControlPreviewLifecycle(t *testing.T) {
	p := fixtureControl(t)
	v := webPreview{Session: "one", Title: "Choose", Kind: "choices", Options: []string{"A", "B"}}
	first, err := publishPreview(v, "one")
	if err != nil {
		t.Fatal(err)
	}
	next, err := publishPreview(v, "one")
	if err != nil || next.Revision != 2 {
		t.Fatalf("replacement %v %v", next, err)
	}
	answer := func(x webPreview, option string, want int) {
		b, _ := json.Marshal(previewReply{x.ID, x.Revision, option, "Looks right"})
		w := controlTestRequest(p, "POST", "/api/previews/respond", string(b), true)
		if w.Code != want {
			t.Fatalf("reply got %d expected %d", w.Code, want)
		}
	}
	overview := controlTestRequest(p, "GET", "/api/overview", "", true)
	if !strings.Contains(overview.Body.String(), next.ID) || strings.Contains(overview.Body.String(), first.ID) {
		t.Fatal("overview has stale preview")
	}
	answer(first, "A", 409)
	answer(next, "unknown", 409)
	answer(next, "B", 200)
	answer(next, "B", 409)
	list, err := previewStore(nil)
	if err != nil || list[0].Status != "answered" || list[1].Status != "replaced" {
		t.Fatal(list, err)
	}
}
func TestControlProviderChallenge(t *testing.T) {
	f := accountFlow{provider: "codex", public: accountChallenge{State: "pending"}}
	_, _ = f.Write([]byte("discard this https://auth.openai.com.invalid/test https://auth.openai.com/codex/device\nABCD-EFGH"))
	if f.public.Code != "ABCD-EFGH" || f.public.URL != "https://auth.openai.com/codex/device" {
		t.Fatal("invalid challenge parsing")
	}
	for _, bad := range []string{"http://claude.ai/login", "https://a@claude.ai/login", "https://claude.ai.bad/", "https://claude.ai:8080"} {
		if allowedProviderURL("claude", bad) {
			t.Errorf("allowed %s", bad)
		}
	}
}
func TestBrowserVerificationGate(t *testing.T) {
	brief := "## Acceptance\nrun: node tests\n## Verification\nbrowser: required\n"
	if !browserRequired(brief) || browserEvidence(brief, []loopCheck{{Cmd: "node tests", Tail: "1 skipped"}}) == "" {
		t.Fatal("skipped required test passed")
	}
	if browserEvidence(brief, []loopCheck{{Cmd: "node tests", Tail: "PTLN_BROWSER_VERIFIED\n"}}) != "" {
		t.Fatal("receipt missed")
	}
	if browserEvidence(brief, []loopCheck{{Cmd: "node tests", Exit: 1}}) != "" {
		t.Fatal("assertion mislabeled")
	}
	if browserRequired("## Goal\nbrowser: required") {
		t.Fatal("outside verification")
	}
}
func TestControlBrowser(t *testing.T) {
	browser := os.Getenv("PARTYLINE_TEST_CHROME")
	if browser == "" || os.Getenv("PARTYLINE_BROWSER_TEST") == "" {
		t.Skip("explicit test browser needed")
	}
	p := fixtureControl(t)
	if _, err := publishPreview(webPreview{Kind: "chart", Title: "Sample chart", Chart: &panelChart{Type: "bar", Title: "Minutes", Labels: []string{"A", "B"}, Series: []panelSeries{{Name: "Times", Values: []float64{1, 3}}}}}, ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/overview" {
			if cookie, err := r.Cookie("fixture"); err == nil && cookie.Value != "/overview" {
				for _, path := range []string{"/jobs", "/settings", "/machines", "/previews"} {
					if cookie.Value == path {
						http.Redirect(w, r, path, 303)
						return
					}
				}
			}
		}
		if path := r.URL.Query().Get("fixture"); path != "" {
			http.SetCookie(w, &http.Cookie{Name: "fixture", Value: path, Path: "/"})
		}
		p.ServeHTTP(w, r)
	})}
	go srv.Serve(p.ln)
	defer srv.Shutdown(context.Background())
	// The browser first exchanges a one-time token and then visits each signed-in route.
	for _, test := range []struct{ path, text string }{{"/overview", "Review worker layout"}, {"/jobs", "Example job"}, {"/previews", "Sample chart"}, {"/settings", "Default review"}, {"/machines", "Machines"}} {
		t.Run(test.path[1:], func(t *testing.T) {
			dir := t.TempDir()
			p.mu.Lock()
			p.opener, _ = localPageSecret()
			p.mu.Unlock()
			link := p.address() + "&to=overview&fixture=" + test.path
			cmd := func(link string) string {
				c := exec.CommandContext(ctx, browser, "--headless", "--no-first-run", "--disable-gpu", "--disable-background-networking", "--user-data-dir="+dir, "--virtual-time-budget=3000", "--dump-dom", link)
				out, err := c.Output()
				if err != nil {
					t.Fatal(err)
				}
				return string(out)
			}
			html := cmd(link)
			if !strings.Contains(html, test.text) || strings.Contains(html, `aria-busy="true"`) {
				t.Fatalf("render not complete for %s (%d bytes)", test.path, len(html))
			}
		})
	}
}

func TestControlPairing(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true
	post := func(path, body string, age time.Duration, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		if !p.setCookie(rec, time.Now().Add(-age)) {
			t.Fatal("test login failed")
		}
		r := httptest.NewRequest("POST", "http://127.0.0.1:"+p.port+"/api/machines/"+path, strings.NewReader(body))
		r.AddCookie(rec.Result().Cookies()[0])
		r.Header.Set(localPageTokenHeader, p.headerToken())
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s status %d", path, w.Code)
		}
		return w.Body.String()
	}
	post("init", `{"confirm":true}`, 20*time.Minute, 403)
	post("init", `{"confirm":true}`, 0, 200)
	post("invite", "{}", 20*time.Minute, 403)
	post("invite", "{}", 0, 200)
	post("action", `{"id":"worker","action":"resume"}`, 20*time.Minute, 403)
	n, err := localCluster()
	if err != nil {
		t.Fatal(err)
	}
	db, err := n.database()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inv, err := db.Invite(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(n.protocol(db))
	defer server.Close()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".partyline"), 0700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"url":%q,"name":"worker","invitation":%q}`, server.URL, inv.Invitation)
	post("pair", body, 20*time.Minute, 403)
	text := post("pair", body, 0, 200)
	nodes, err := db.Machines(time.Now())
	if err != nil || len(nodes) != 1 || nodes[0].State != "pending" || !strings.Contains(text, nodes[0].ID) || strings.Contains(text, inv.Invitation) {
		t.Fatal("pairing did not create pending worker")
	}
}

func TestControlProviderLocalFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("OPENAI_API_KEY", "inherited-test-value")
	bin := filepath.Join(home, "codex")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
test -z "$OPENAI_API_KEY" || exit 4
test "$1" = login || exit 5
test "$2" = --with-api-key || exit 6
test "$#" = 2 || exit 7
read -r key
test "$key" = fixture-submission || exit 8
printf 'fixture-submission'
`), 0700); err != nil {
		t.Fatal(err)
	}
	flow, err := launchAccountFlow(accountRequest{Provider: "codex", Action: "key", Key: "fixture-submission"}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer flow.cancel()
	deadline := time.Now().Add(5 * time.Second)
	for flow.snapshot().State == "pending" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	result := flow.snapshot()
	body, err := json.Marshal(result)
	if err != nil || result.State != "connected" || strings.Contains(string(body), "fixture-submission") {
		t.Fatal("CLI sign-in failed or included key in response")
	}
}

func TestControlWorkerHealthOptIn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if workerHealth() != nil {
		t.Fatal("worker shared health without consent")
	}
	if err := writeSettings(loopSettings{ShareWorkerHealth: true}); err != nil {
		t.Fatal(err)
	}
	if err := writeJobsJSON(scratchHealthPath(), storageHealth{Last: controlTime(time.Now()), Failed: 2}); err != nil {
		t.Fatal(err)
	}
	h := workerHealth()
	if h == nil || h.CleanupFailures == nil || *h.CleanupFailures != 2 {
		t.Fatal("missing cleanup report")
	}
}
