package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// The one local Partyline page: a small server on loopback with routes, static files embedded in
// the binary and no outside request of any kind. It starts with usage and later holds the loops
// board. Who may talk to it:
//
//   - only this machine: it listens on 127.0.0.1, and a request whose Host is not its own
//     127.0.0.1:<port> or localhost:<port> is refused, so a name that was re-pointed at loopback
//     (DNS rebinding) gets nothing;
//   - only whoever opened the address the command printed: its one-time token is exchanged, once,
//     for a cookie, and every other request needs that cookie;
//   - a request that changes anything also needs the page's token in a header, which a form or a
//     link on another site cannot send.
//
// That keeps other websites out. It does not keep out other programs or other users of the same
// machine: a browser sends the cookie to any server on 127.0.0.1 whatever its port, and the
// one-time address is visible in the arguments of the command that opens the browser.

//go:embed localpage
var localPageFiles embed.FS

// localPagePolicy lets the page load and call only its own origin.
const localPagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

const localPageTokenHeader = "X-Partyline-Token"

// localPageTimerHeader marks a request the page made by itself, on a timer.
const localPageTimerHeader = "X-Partyline-Timer"

// localPageIdle is how long the server stays up with nobody doing anything on the page.
var localPageIdle = 15 * time.Minute

type localPage struct {
	ln     net.Listener
	port   string
	mux    *http.ServeMux
	static http.Handler

	mu     sync.Mutex
	opener string // the one-time token in the opened address; "" once exchanged
	cookie string // what the exchange hands the browser
	token  string // what a state-changing request carries in a header
	secret string // what proves this server wrote page.json (localpage_live.go); "" until it has
	last   time.Time
}

func localPageSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// newLocalPage listens on a free loopback port. Nothing is served until serve is called.
func newLocalPage() (*localPage, error) {
	p := &localPage{mux: http.NewServeMux(), last: time.Now()}
	var err error
	for _, s := range []*string{&p.opener, &p.cookie, &p.token} {
		if *s, err = localPageSecret(); err != nil {
			return nil, err
		}
	}
	files, err := fs.Sub(localPageFiles, "localpage")
	if err != nil {
		return nil, err
	}
	p.static = http.FileServerFS(files)
	if p.ln, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
		return nil, err
	}
	p.port = strconv.Itoa(p.ln.Addr().(*net.TCPAddr).Port)
	// The page asks for the header token once it holds the cookie.
	p.read("/api/session", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"token":%q}`+"\n", p.token)
	})
	return p, nil
}

// address is what the command prints and opens: the page, with the one-time token.
func (p *localPage) address() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return "http://127.0.0.1:" + p.port + "/?token=" + p.opener
}

func (p *localPage) cookieName() string { return "ptln_page_" + p.port } // browsers do not keep cookies apart by port; the name does

// read registers a route that only reads.
func (p *localPage) read(path string, h http.HandlerFunc) {
	p.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "this address only answers GET", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	})
}

// change registers a route that changes something: POST, from the page itself, with its token.
func (p *localPage) change(path string, h http.HandlerFunc) {
	p.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "this address only answers POST", http.StatusMethodNotAllowed)
			return
		}
		origin := r.Header.Get("Origin")
		if !same(r.Header.Get(localPageTokenHeader), p.token) || (origin != "" && origin != "http://"+r.Host) {
			http.Error(w, "refused: this request needs the page's token", http.StatusForbidden)
			return
		}
		h(w, r)
	})
}

func same(got, want string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (p *localPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", localPagePolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if r.Host != "127.0.0.1:"+p.port && r.Host != "localhost:"+p.port {
		http.Error(w, "refused: this page answers only at its own loopback address", http.StatusForbidden)
		return
	}
	// Before the cookie: a second `ptln usage --web` asks whether this is the server its record
	// names, with a nonce. The answer says nothing to anyone who cannot read the record, and the
	// question is not use.
	if r.URL.Path == localPageProbe && r.Method == http.MethodGet {
		p.mu.Lock()
		secret := p.secret
		p.mu.Unlock()
		nonce := r.URL.Query().Get("nonce")
		if secret == "" || len(nonce) != 64 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		fmt.Fprintln(w, localPageProof(secret, nonce))
		return
	}
	held := false
	if c, err := r.Cookie(p.cookieName()); err == nil {
		held = same(c.Value, p.cookie)
	}
	token := ""
	if r.URL.Path == "/" {
		token = r.URL.Query().Get("token")
	}
	// Where an opened address lands once it is let in: the usage page, or the board when asked.
	landing := "/"
	if r.URL.Path == "/" && r.URL.Query().Get("to") == "board" {
		landing = "/board"
	}
	switch {
	case held && token != "" && r.Method == http.MethodGet:
		// The printed address opened again by whoever already holds the cookie: the page, whatever
		// the token is, and the token is not looked at.
		http.Redirect(w, r, landing, http.StatusSeeOther)
		return
	case held:
	case token != "" && r.Method != http.MethodGet:
		// A link preview or a prefetch asks with HEAD: it must not use the address up.
		http.Error(w, "refused: open this address with GET", http.StatusMethodNotAllowed)
		return
	case token != "":
		p.mu.Lock()
		ok := same(token, p.opener)
		if ok {
			p.opener = "" // one use
		} else {
			ok = takeLocalPageToken(token) // minted by a later `ptln usage --web` (localpage_live.go)
		}
		if ok {
			p.last = time.Now()
		}
		p.mu.Unlock()
		if !ok {
			http.Error(w, "refused: this address was already used or is not the one `ptln usage --web` printed. Run it again for a new one.", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: p.cookieName(), Value: p.cookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, landing, http.StatusSeeOther)
		return
	default:
		http.Error(w, "refused: open the address `ptln usage --web` printed", http.StatusForbidden)
		return
	}
	// Only what a person did keeps the server up: the page marks the refreshes its own timer makes,
	// so a tab left open does not hold the server for ever.
	if r.Header.Get(localPageTimerHeader) == "" {
		p.mu.Lock()
		p.last = time.Now()
		p.mu.Unlock()
	}
	if _, pattern := p.mux.Handler(r); pattern != "" {
		p.mux.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "this address only answers GET", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "/" {
		if len(r.URL.Path) < len("/static/") || r.URL.Path[:len("/static/")] != "/static/" {
			http.NotFound(w, r)
			return
		}
		r = r.Clone(r.Context())
		r.URL.Path = r.URL.Path[len("/static"):]
	}
	p.static.ServeHTTP(w, r)
}

// serve answers requests until ctx ends or nobody has asked anything for localPageIdle.
func (p *localPage) serve(ctx context.Context) error {
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(p.ln) }()
	every := localPageIdle / 10
	if every < 10*time.Millisecond {
		every = 10 * time.Millisecond
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
		case <-tick.C:
			p.mu.Lock()
			idle := time.Since(p.last) > localPageIdle
			p.mu.Unlock()
			if !idle {
				continue
			}
		}
		stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(stop); err != nil {
			_ = srv.Close()
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
