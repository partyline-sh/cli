package main

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// pageOpens collects the addresses usageOpen was given, in place of a browser.
type pageOpens struct {
	sync.Mutex
	addresses []string
}

func (o *pageOpens) wait(t *testing.T, n int) string {
	t.Helper()
	for i := 0; i < 1000; i++ {
		o.Lock()
		if len(o.addresses) >= n {
			defer o.Unlock()
			return o.addresses[n-1]
		}
		o.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("address %d was never opened", n)
	return ""
}

func TestLocalPageIsReusedWithAFreshToken(t *testing.T) {
	f := newUsageFixture(t)
	prevIdle, prevOpen := localPageIdle, usageOpen
	t.Cleanup(func() { localPageIdle, usageOpen = prevIdle, prevOpen })
	localPageIdle = time.Hour
	opens := &pageOpens{}
	usageOpen = func(a string) { opens.Lock(); opens.addresses = append(opens.addresses, a); opens.Unlock() }
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status := func(address string) int {
		t.Helper()
		res, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	record, tokens := filepath.Join(f.home, ".partyline", "usage", "page.json"), filepath.Join(f.home, ".partyline", "usage", "page-tokens")

	// A stale record is ignored: a process that is gone, then a port nothing answers on.
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPort, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close()
	for what, stale := range map[string]localPageRecord{"a dead pid": {PID: gone.Process.Pid, Port: deadPort, Secret: "s"}, "a port not answering": {PID: os.Getpid(), Port: deadPort, Secret: "s"}} {
		b, _ := json.Marshal(stale)
		f.write(record, string(b))
		if port, ok := liveLocalPage(); ok {
			t.Fatalf("a record with %s counts as a live server on %s", what, port)
		}
	}

	// The first command starts the server and replaces the stale record with its own.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- usageWebRun(ctx, io.Discard, true) }()
	first, err := url.Parse(opens.wait(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	var rec localPageRecord
	b, _ := os.ReadFile(record)
	if json.Unmarshal(b, &rec) != nil || rec.PID != os.Getpid() || rec.Port != first.Port() || rec.Port == deadPort || len(rec.Secret) != 64 || mode(record) != 0o600 {
		t.Fatalf("page.json = %s (mode %o), want this process on port %s", b, mode(record), first.Port())
	}

	// A second command starts no server: it returns at once with a fresh address on the same port.
	var out strings.Builder
	if err := usageWebRun(context.Background(), &out, true); err != nil {
		t.Fatal(err)
	}
	second, _ := url.Parse(opens.wait(t, 2))
	token := second.Query().Get("token")
	if second.Port() != first.Port() || token == "" || token == first.Query().Get("token") || !strings.Contains(out.String(), second.String()) {
		t.Fatalf("second address %s after %s", second, first)
	}
	if b, _ := os.ReadFile(record); json.Unmarshal(b, &rec) != nil || rec.Port != first.Port() {
		t.Fatalf("the second command replaced the record: %s", b)
	}
	// The directory holds the two links' hashes (the first command's link is minted the same
	// way), and nothing else: no token, and no content but whether the link may decide.
	firstHash := localPageTokenHash(first.Query().Get("token"))
	entries, _ := os.ReadDir(tokens)
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
		if b, _ := os.ReadFile(filepath.Join(tokens, e.Name())); (string(b) != "decide\n" && string(b) != "view\n") || mode(filepath.Join(tokens, e.Name())) != 0o600 {
			t.Fatalf("a token file has content %q or mode %o", b, mode(filepath.Join(tokens, e.Name())))
		}
	}
	if len(entries) != 2 || !names[localPageTokenHash(token)] || !names[firstHash] || names[token] || mode(tokens) != 0o700 {
		t.Fatalf("page-tokens (mode %o) holds %v", mode(tokens), entries)
	}
	// The fresh token is accepted once, and its file goes as it is.
	if got := status(second.String()); got != http.StatusSeeOther {
		t.Fatalf("the fresh address answered %d", got)
	}
	if entries, _ := os.ReadDir(tokens); len(entries) != 1 || entries[0].Name() != firstHash {
		t.Fatalf("a used token's file is still there: %v", entries)
	}
	if got := status(second.String()); got != http.StatusForbidden {
		t.Fatalf("the fresh address worked twice: %d", got)
	}
	// A token nobody opened in time is refused.
	old, err := mintLocalPageToken()
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-localPageTokenLife - time.Second)
	if err := os.Chtimes(filepath.Join(tokens, localPageTokenHash(old)), past, past); err != nil {
		t.Fatal(err)
	}
	if got := status("http://127.0.0.1:" + first.Port() + "/?token=" + old); got != http.StatusForbidden {
		t.Fatalf("a token older than %s answered %d", localPageTokenLife, got)
	}
	// Nor is one dated in the future, which would otherwise outlive its minute; it is removed.
	ahead, err := mintLocalPageToken()
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(tokens, localPageTokenHash(ahead)), future, future); err != nil {
		t.Fatal(err)
	}
	if got := status("http://127.0.0.1:" + first.Port() + "/?token=" + ahead); got != http.StatusForbidden {
		t.Fatalf("a token dated in the future answered %d", got)
	}
	if left, _ := os.ReadDir(tokens); len(left) != 1 || left[0].Name() != firstHash {
		t.Errorf("token files left behind: %v", left)
	}
	if tmp, _ := filepath.Glob(filepath.Join(filepath.Dir(record), "page-*.tmp")); len(tmp) != 0 {
		t.Errorf("temporary record files left behind: %v", tmp)
	}
	// The first command's own address is unchanged by all this: it still works, once.
	if a, b := status(first.String()), status(first.String()); a != http.StatusSeeOther || b != http.StatusForbidden {
		t.Fatalf("the first address answered %d then %d", a, b)
	}

	// The server removes its record when it stops.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("page.json is still there after the server stopped: %v", err)
	}
}

// A stale page.json whose port ANSWERS is not a live server. Here another listener has the port
// and answers everything as the page would, policy header included: it cannot prove it wrote the
// record, so it is sent no token, no browser is opened on it, and a server of our own starts.
func TestLocalPageIgnoresAnImpostor(t *testing.T) {
	f := newUsageFixture(t)
	prevIdle, prevOpen := localPageIdle, usageOpen
	t.Cleanup(func() { localPageIdle, usageOpen = prevIdle, prevOpen })
	localPageIdle = time.Hour
	opens := &pageOpens{}
	usageOpen = func(a string) { opens.Lock(); opens.addresses = append(opens.addresses, a); opens.Unlock() }

	var mu sync.Mutex
	var asked []string
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.String())
		mu.Unlock()
		w.Header().Set("Content-Security-Policy", localPagePolicy)
		fmt.Fprintln(w, strings.Repeat("ab", 32)) // something shaped like a proof
	}))
	defer impostor.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(impostor.URL, "http://"))
	record := filepath.Join(f.home, ".partyline", "usage", "page.json")
	b, _ := json.Marshal(localPageRecord{PID: os.Getpid(), Port: port, Secret: strings.Repeat("cd", 32)})
	f.write(record, string(b))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- usageWebRun(ctx, io.Discard, true) }()
	opened, err := url.Parse(opens.wait(t, 1))
	cancel()
	if err != nil || <-done != nil {
		t.Fatal(err)
	}
	if opened.Port() == port {
		t.Errorf("the browser was opened on the impostor: %s", opened)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, u := range asked {
		if strings.Contains(u, "token=") || !strings.HasPrefix(u, localPageProbe+"?nonce=") {
			t.Errorf("the impostor was sent %s", u)
		}
	}
	if len(asked) == 0 {
		t.Error("the impostor was never asked to prove itself: the test proves nothing")
	}
	// The one token minted is for our own server's link, the one opened.
	if left, _ := os.ReadDir(filepath.Join(f.home, ".partyline", "usage", "page-tokens")); len(left) != 1 || left[0].Name() != localPageTokenHash(opened.Query().Get("token")) {
		t.Errorf("a token was minted for it: %v", left)
	}

	// A port is a number in range, in its own digits; the address is built from nothing else.
	for _, bad := range []string{"0", "65536", "0080", "80@example.invalid", "80/x", " 80", ""} {
		b, _ := json.Marshal(localPageRecord{PID: os.Getpid(), Port: bad, Secret: "s"})
		f.write(record, string(b))
		if _, ok := readLocalPageRecord(); ok {
			t.Errorf("port %q was accepted", bad)
		}
	}
}

// ⇧W in the ctrl-\ menu runs `ptln web` under the tmux server, detached from the popup; the line
// under the heading names the key and, once a server has recorded itself, its address; the Commands
// tab lists the entry beside Usage.
func TestMenuOpensTheLocalPage(t *testing.T) {
	motionEnv(t)
	m, calls := testMenu(t, "%2")
	if out := menuSnapshot(m); !strings.Contains(out, "⇧W web page in your browser\n") {
		t.Fatalf("the Sessions tab does not name the key:\n%s", out)
	}
	m.webAddr = "127.0.0.1:57856"
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	checkGolden(t, "menu-web-address-80x24", sized.(menuModel))
	commands, _ := menuPress(m, "tab")
	if out := menuSnapshot(commands); !strings.Contains(out, "⇧W  web page — usage, loops and boundaries in your browser") || !strings.Contains(out, "usage — tokens today and this week") {
		t.Fatalf("the Commands tab does not list the page and the Usage screen:\n%s", out)
	}
	picked, cmd := menuPress(m, menuWebPageKey)
	runAfter(picked)
	if !isQuit(cmd) || len(calls.picked) != 1 || calls.picked[0] != menuWebPageLabel {
		t.Fatalf("W picked %v, quit %v", calls.picked, isQuit(cmd))
	}
	// What the pick runs: a background job of the tmux server, not a child of the popup.
	log := fixtureFake(t)
	for key, want := range map[string]string{menuWebPageKey: "run-shell -b ptln web >/dev/null 2>&1", "u": "run-shell -b ptln tmux --usage-tab"} {
		for _, it := range tmuxCommandItems("ptln") {
			if it.key == key {
				if err := menuPick(it, ""); err != nil {
					t.Fatal(err)
				}
			}
		}
		if b, _ := os.ReadFile(log); !strings.Contains(string(b), want+"\n") {
			t.Errorf("%s did not run %q:\n%s", key, want, b)
		}
	}
}
