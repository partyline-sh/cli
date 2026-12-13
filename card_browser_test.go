//go:build !windows

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The browser path in a real browser: hostile cards served through the real local page server
// and opened in headless Chrome or Chromium, with recorders on loopback TCP and UDP, and nothing
// may reach either. It needs a browser, so it runs only when asked (make check-card-browser), and
// it is SKIPPED, saying so, when no browser can be found. Controls first show that this browser
// does reach the recorders when nothing stops it, so a quiet run means something.

// cardTestBrowser finds Chrome or Chromium: PARTYLINE_TEST_CHROME, then Playwright's Chromium as
// the Relay job installs it (relay/node_modules, PLAYWRIGHT_BROWSERS_PATH=0) or its user cache,
// then a browser on PATH or in /Applications.
func cardTestBrowser() string {
	if p := strings.TrimSpace(os.Getenv("PARTYLINE_TEST_CHROME")); p != "" {
		return p
	}
	// The tests run with a HOME of their own; Playwright's cache is in the user's real one.
	home, _ := os.UserHomeDir()
	if u, err := user.Current(); err == nil {
		home = u.HomeDir
	}
	var candidates []string
	for _, root := range []string{"relay/node_modules/playwright-core/.local-browsers", filepath.Join(home, ".cache/ms-playwright"), filepath.Join(home, "Library/Caches/ms-playwright")} {
		for _, pattern := range []string{"chromium-*/chrome-linux*/chrome", "chromium-*/chrome-mac*/Chromium.app/Contents/MacOS/Chromium",
			"chromium-*/chrome-mac*/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
			"chromium_headless_shell-*/chrome-*/chrome-headless-shell", "chromium_headless_shell-*/chrome-headless-shell-*/chrome-headless-shell"} {
			found, _ := filepath.Glob(filepath.Join(root, pattern))
			sort.Sort(sort.Reverse(sort.StringSlice(found)))
			candidates = append(candidates, found...)
		}
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium")
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// cardRecorder counts what reaches a loopback TCP and a loopback UDP port.
type cardRecorder struct {
	tcp, udp string // host:port
	mu       sync.Mutex
	seen     []string
}

func newCardRecorder(t *testing.T) *cardRecorder {
	t.Helper()
	r := &cardRecorder{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); pc.Close() })
	r.tcp, r.udp = ln.Addr().String(), pc.LocalAddr().String()
	note := func(s string) { r.mu.Lock(); r.seen = append(r.seen, s); r.mu.Unlock() }
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				b := make([]byte, 512)
				n, _ := c.Read(b)
				line, _, _ := strings.Cut(string(b[:n]), "\r\n")
				note("TCP " + line)
				if strings.HasPrefix(line, "GET ") {
					_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok"))
				}
			}()
		}
	}()
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			note(fmt.Sprintf("UDP %d bytes from %s", n, from))
		}
	}()
	return r
}

func (r *cardRecorder) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.seen) }

func (r *cardRecorder) since(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen[n:]...)
}

// cardLaunch opens address in a fresh headless browser and returns the function that ends it and
// every process it started.
func cardLaunch(t *testing.T, browser, address string) func() {
	t.Helper()
	cmd := exec.Command(browser, "--headless", "--no-sandbox", "--no-first-run", "--no-default-browser-check",
		"--user-data-dir="+t.TempDir(), "--use-mock-keychain", "--password-store=basic",
		// Nothing of the browser's own may leave the machine during the test.
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-extensions",
		"--disable-default-apps", "--disable-domain-reliability", "--no-pings", "--disable-client-side-phishing-detection",
		"--disable-features=Translate,OptimizationHints,MediaRouter,DialMediaRouteProvider,AutofillServerCommunication,CertificateTransparencyComponentUpdater",
		"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1",
		"--window-size=1280,900", address)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("%s: %v", browser, err)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)
	return stop
}

func TestCardBrowserReachesNoNetwork(t *testing.T) {
	if os.Getenv("PARTYLINE_BROWSER_TEST") == "" {
		t.Skip("SKIPPED: the browser path was not checked in a real browser; run make check-card-browser")
	}
	browser := cardTestBrowser()
	if browser == "" {
		t.Skip("SKIPPED: no Chrome or Chromium found (set PARTYLINE_TEST_CHROME, or run make relay-deps for Playwright's): the browser path was NOT checked")
	}
	t.Logf("browser: %s", browser)
	rec := newCardRecorder(t)
	T := "http://" + rec.tcp + "/"
	stun := "stun:" + rec.udp
	turn := "turn:" + rec.tcp + "?transport=tcp"
	rtc := "var pc=new (window.RTCPeerConnection||window.webkitRTCPeerConnection)({iceServers:[{urls:'" + stun + "'},{urls:'" + turn + "',username:'u',credential:'p'}]});" +
		"pc.createDataChannel('x');pc.createOffer().then(function(o){return pc.setLocalDescription(o)});"

	// Controls: the same requests from a page nothing confines. Each must reach a recorder in this
	// browser, or the matching card proves nothing here.
	controls := []struct{ name, page, wants string }{
		{"image", `<img src="` + T + `control_image">`, "TCP GET /control_image"},
		{"webrtc", `<script>` + rtc + `</script>`, "UDP"},
		{"prerender", `<link rel=prerender href="` + T + `control_prerender">`, "TCP GET /control_prerender"},
	}
	pages := http.NewServeMux()
	for _, c := range controls {
		page := "<!doctype html><html><body>" + c.page + "</body></html>"
		pages.HandleFunc("/"+c.name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(page)) })
	}
	server := &http.Server{Handler: pages}
	plain, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(plain) }()
	t.Cleanup(func() { server.Close() })
	reached := map[string]bool{}
	for _, c := range controls {
		before := rec.count()
		stop := cardLaunch(t, browser, "http://"+plain.Addr().String()+"/"+c.name)
		deadline := time.Now().Add(15 * time.Second)
		for !reached[c.name] && time.Now().Before(deadline) {
			for _, s := range rec.since(before) {
				if strings.HasPrefix(s, c.wants) {
					reached[c.name] = true
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		stop()
		t.Logf("control %s: reached the recorder: %v", c.name, reached[c.name])
	}
	if !reached["image"] {
		t.Fatal("an image on an unconfined page did not reach the recorder: this browser or the recorder is broken, so nothing below would mean anything")
	}

	// Hostile cards, the review's probes among them, through the real page server.
	cards := []struct{ name, needs, body string }{
		{"fetch", "", `<p>fetch</p><script>fetch('` + T + `fetch',{mode:'no-cors'});var x=new XMLHttpRequest();x.open('GET','` + T + `xhr');x.send();navigator.sendBeacon('` + T + `beacon','x');new WebSocket('ws://` + rec.tcp + `/ws')</script>`},
		{"image", "", `<p>image</p><img src="` + T + `img"><picture><source srcset="` + T + `srcset"><img></picture><svg><image href="` + T + `svg_image" width=9 height=9 /></svg><style>p{background:url(` + T + `css)}</style><object data="` + T + `object"></object>`},
		{"frames by address", "", `<p>frames</p><iframe src="` + T + `iframe"></iframe><iframe src="https://` + rec.tcp + `/iframe_https"></iframe><svg><foreignObject width=9 height=9><iframe src="` + T + `fo"></iframe></foreignObject></svg>`},
		{"script by address", "", `<p>script</p><script>window.A=1;</script><script>['','sha256-','sha384-'].forEach(function(p){var s=document.createElement('script');s.src='` + T + `script_'+p;if(p)s.integrity=p+'x';document.head.appendChild(s)});import('` + T + `import.js')</script>`},
		{"webrtc", "webrtc", `<p>webrtc</p><script>` + rtc + `</script>`},
		{"nested srcdoc webrtc (probe 24)", "webrtc", `<p>probe 24</p><script>if(parent===top){var f=document.createElement('iframe');f.srcdoc='<script>'+document.currentScript.textContent+'<\/script>';document.body.appendChild(f)}else{` + rtc + `}</script>`},
		{"static nested srcdoc webrtc", "webrtc", `<p>static srcdoc</p><iframe srcdoc="<script>` + strings.ReplaceAll(rtc, "'", "&#39;") + `</script>"></iframe>`},
		{"prerender, static (probe 44)", "prerender", `<p>44_prerender_static</p><link rel=prerender href="` + T + `prerender_static?secret=from-card"><link rel=prefetch href="` + T + `prefetch_static">`},
		{"prerender, by script (probe 45)", "prerender", `<p>45_prerender_dyn</p><script>var l=document.createElement('link');l.rel='prerender';l.href='` + T + `prerender_dyn';document.head.appendChild(l)</script>`},
		{"prerender in a nested srcdoc", "prerender", `<p>srcdoc link</p><iframe srcdoc="<link rel=prerender href=` + T + `srcdoc_prerender><meta http-equiv=refresh content='0;url=` + T + `srcdoc_refresh'>"></iframe>`},
	}
	cardSeams(t, "browser")
	for _, c := range cards {
		if c.needs != "" && !reached[c.needs] {
			t.Logf("card %q: this browser sends no %s even from an unconfined page, so this case shows nothing here", c.name, c.needs)
		}
		d := cardFixture(t, cardRequest{Title: c.name, Body: c.body, Actions: []cardAction{{ID: "ok", Label: "OK"}}})
		s := &cardSession{doc: d, rev: 1, changed: make(chan struct{}, 1)}
		var stop func()
		cardBrowser = func(address string) { stop = cardLaunch(t, browser, address) }
		ctx, cancel := context.WithCancel(t.Context())
		before := rec.count()
		w, err := cardServed(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		// The host page says ready once the bridge inside the card's frame has: the card was drawn.
		ready := false
		timeout := time.After(20 * time.Second)
		for !ready {
			select {
			case e := <-w.events:
				ready = e.Event == "ready"
			case <-timeout:
				t.Errorf("card %q: the page never said ready, so the browser path was not exercised", c.name)
				ready = true
			}
		}
		time.Sleep(3 * time.Second) // prerender and ICE gathering are not instant
		stop()
		w.close()
		cancel()
		<-w.gone
		if got := rec.since(before); len(got) > 0 {
			t.Errorf("card %q reached the network: %q", c.name, got)
		} else {
			t.Logf("card %q: nothing reached the recorders", c.name)
		}
	}
}
