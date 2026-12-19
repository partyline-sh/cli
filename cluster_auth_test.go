package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

func TestClusterAccountRelay(t *testing.T) {
	p := fixtureControl(t)
	p.machine = true
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	trace := filepath.Join(t.TempDir(), "received")
	t.Setenv("ACCOUNT_TEST_RECEIPT", trace)
	for name, script := range map[string]string{
		"codex": `#!/bin/sh
case "$2" in
status) test -f "$ACCOUNT_TEST_RECEIPT";;
--with-api-key) read -r key && test "$key" = fixture-worker-key && printf received > "$ACCOUNT_TEST_RECEIPT";;
*) exit 1;;
esac`,
		"claude": `#!/bin/sh
case "$2" in
status) exit 1;;
login) printf 'https://claude.ai/oauth/authorize?state=fixture-private-challenge\n'; read -r code && test "$code" = fixture-callback;;
*) exit 1;;
esac`,
	} {
		jobsTestOK(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0700))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n, err := localCluster()
	jobsTestOK(t, err)
	jobsTestOK(t, n.cli(ctx, []string{"init"}, nil, io.Discard))
	db, err := n.database()
	jobsTestOK(t, err)
	defer db.Close()
	relay, err := n.startAccountRelay(ctx, db)
	jobsTestOK(t, err)
	defer relay.Close()
	handler := n.protocol(db, relay)
	inspect := func(payload []byte) {
		for _, marker := range []string{"fixture-worker-key", "fixture-private-challenge", "fixture-callback"} {
			if bytes.Contains(payload, []byte(marker)) {
				t.Error("relay exposed a provider secret")
			}
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		inspect(b)
		r.Body = io.NopCloser(bytes.NewReader(b))
		capture := httptest.NewRecorder()
		handler.ServeHTTP(capture, r)
		inspect(capture.Body.Bytes())
		w.WriteHeader(capture.Code)
		_, _ = w.Write(capture.Body.Bytes())
	}))
	defer server.Close()
	wk := clusterNode{home: t.TempDir(), dir: t.TempDir()}
	inv, err := db.Invite(time.Now())
	jobsTestOK(t, err)
	jobsTestOK(t, wk.cli(ctx, []string{"pair", server.URL, "fixture-worker"}, strings.NewReader(inv.Invitation), io.Discard))
	cfg, err := wk.worker()
	jobsTestOK(t, err)
	worker := cluster.Fingerprint(cfg.Token)
	jobsTestOK(t, db.Action(worker, "approve", worker))
	if wk.accountsAllowed(cfg) {
		t.Fatal("enabled before consent")
	}
	makeCookie := func(age time.Duration) *http.Cookie {
		rec := httptest.NewRecorder()
		if !p.setCookie(rec, time.Now().Add(-age)) {
			t.Fatal("could not make fixture cookie")
		}
		return rec.Result().Cookies()[0]
	}
	session := makeCookie(time.Minute)
	web := func(cookie *http.Cookie, b *accountBox) (int, []byte) {
		payload, _ := json.Marshal(map[string]any{"worker": worker, "box": b})
		inspect(payload)
		req := httptest.NewRequest("POST", "http://127.0.0.1:"+p.port+"/api/machines/accounts", bytes.NewReader(payload))
		req.AddCookie(cookie)
		req.Header.Set(localPageTokenHeader, p.headerToken())
		res := httptest.NewRecorder()
		p.ServeHTTP(res, req)
		inspect(res.Body.Bytes())
		return res.Code, res.Body.Bytes()
	}
	if status, _ := web(makeCookie(20*time.Minute), nil); status != 403 {
		t.Fatal("stale session", status)
	}
	if status, _ := web(session, nil); status != 409 {
		t.Fatal("worker without consent", status)
	}
	jobsTestOK(t, wk.accountConsentCLI([]string{"allow"}, io.Discard))
	changed := cfg
	changed.URL += "other"
	if wk.accountsAllowed(changed) {
		t.Fatal("consent crossed coordinator URL")
	}
	exited := make(chan struct{})
	go func() { defer close(exited); wk.workerAccountLoop(ctx, cfg) }()
	defer func() { cancel(); <-exited }()
	var info accountPoll
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		status, body := web(session, nil)
		if status == 200 {
			jobsTestOK(t, json.Unmarshal(body, &info))
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(info.Public) != 65 {
		t.Fatal("did not receive an ephemeral key")
	}
	if os.Getenv("PARTYLINE_BROWSER_TEST") != "" {
		testClusterBrowserKey(t, p, worker, trace)
		if err := os.Remove(trace); err != nil {
			t.Fatal(err)
		}
	}
	exchange := func(cookie *http.Cookie, a accountRequest) accountResponse {
		private, err := ecdh.P256().GenerateKey(rand.Reader)
		jobsTestOK(t, err)
		gcm, err := accountCipher(private, info.Public, worker)
		jobsTestOK(t, err)
		nonce := make([]byte, gcm.NonceSize())
		_, err = rand.Read(nonce)
		jobsTestOK(t, err)
		plain, _ := json.Marshal(accountCommand{a, time.Now().Add(45 * time.Second).Unix()})
		box := accountBox{private.PublicKey().Bytes(), nonce, gcm.Seal(nil, nonce, plain, []byte("request"))}
		send := func() accountResponse {
			status, body := web(cookie, &box)
			if status != 200 {
				t.Fatalf("web exchange status %d", status)
			}
			var reply accountBox
			jobsTestOK(t, json.Unmarshal(body, &reply))
			decoded, err := gcm.Open(nil, reply.Nonce, reply.Data, []byte("reply"))
			jobsTestOK(t, err)
			var result accountResponse
			jobsTestOK(t, json.Unmarshal(decoded, &result))
			return result
		}
		result := send()
		if a.Action == "key" && send().State != "failed" {
			t.Fatal("replayed encrypted key accepted")
		}
		return result
	}
	key := exchange(session, accountRequest{Provider: "codex", Action: "key", Key: "fixture-worker-key"})
	if key.State != "pending" && key.State != "connected" {
		t.Fatal("key submission failed")
	}
	for wait := time.Now().Add(time.Second); ; {
		if _, err := os.Stat(trace); err == nil {
			break
		}
		if time.Now().After(wait) {
			t.Fatal("fake provider did not receive expected key")
		}
		time.Sleep(time.Millisecond)
	}
	health := exchange(session, accountRequest{Action: "health"})
	if len(health.Accounts) != 3 || health.Accounts[0].State != "Signed in" {
		t.Fatal("provider health failed")
	}
	flow := exchange(session, accountRequest{Provider: "claude", Action: "login"})
	for wait := time.Now().Add(2 * time.Second); flow.URL == "" && time.Now().Before(wait); {
		flow = exchange(session, accountRequest{Provider: "claude", Action: "status", ID: flow.ID})
	}
	if !strings.Contains(flow.URL, "fixture-private-challenge") {
		t.Fatal("challenge missing")
	}
	code := accountRequest{Provider: "claude", Action: "code", ID: flow.ID, Key: "fixture-callback"}
	if v := exchange(makeCookie(2*time.Minute), code); v.State != "failed" {
		t.Fatal("different session submitted callback")
	}
	exchange(session, code)
	for wait := time.Now().Add(2 * time.Second); flow.State == "pending" && time.Now().Before(wait); {
		flow = exchange(session, accountRequest{Provider: "claude", Action: "status", ID: flow.ID})
	}
	if flow.State != "connected" {
		t.Fatal("fake provider did not finish sign-in")
	}
	jobsTestOK(t, wk.accountConsentCLI([]string{"deny"}, io.Discard))
	if wk.accountsAllowed(cfg) {
		t.Fatal("consent survived revocation")
	}
	jobsTestOK(t, db.Action(worker, "remove", ""))
	if status, _ := web(session, nil); status != 403 {
		t.Fatal("removed worker retained access", status)
	}
}

// The test-only page adds one local driver to the production scripts. It drives
// the real browser crypto and key form against the disposable fake CLI above.
func testClusterBrowserKey(t *testing.T, p *localPage, worker, trace string) {
	t.Helper()
	browser := cardTestBrowser()
	if browser == "" {
		t.Fatal("dedicated browser missing")
	}
	data, err := localPageFiles.ReadFile("localpage/control.html")
	jobsTestOK(t, err)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/machines":
			if !p.setCookie(w, time.Time{}) {
				http.Error(w, "cookie", 500)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", localPagePolicy)
			io.WriteString(w, strings.Replace(string(data), "</body>", `<script src="/driver.js" defer></script></body>`, 1))
		case "/driver.js":
			w.Header().Set("Content-Type", "application/javascript")
			io.WriteString(w, `(async () => {
   await PL.session(false);
   await Control.openWorkerAccounts({id:"`+worker+`", name:"Fixture"});
   const row = document.querySelector("dialog .account-row");
   [...row.querySelectorAll("button")].find(b=>b.textContent==="Set API key").click();
   const input=document.querySelector("dialog input[type=password]");
   input.value="fixture-worker-key";
   input.form.requestSubmit();
  })();`)
		default:
			p.ServeHTTP(w, r)
		}
	})}
	go server.Serve(p.ln)
	defer server.Close()
	stop := cardLaunch(t, browser, "http://127.0.0.1:"+p.port+"/machines")
	defer stop()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
		if _, err := os.Stat(trace); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("browser did not deliver fixture to worker")
}
