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
	"os"
	"strconv"
	"sync"
	"time"
)

// The one local Partyline page: a small server on loopback with routes, static files embedded in
// the binary and no outside request of any kind. The background watcher hosts it for as long as
// Partyline runs, on a port that stays the same (web_server.go); a card gets a short-lived one of
// its own (card_served.go). Who may talk to it:
//
//   - only this machine: it listens on 127.0.0.1, and a request whose Host is not its own
//     127.0.0.1:<port> or localhost:<port> is refused, so a name that was re-pointed at loopback
//     (DNS rebinding) gets nothing;
//   - only whoever opened a sign-in link: its one-time token is exchanged, once, for a cookie, and
//     every other request needs that cookie. On the watcher's page the cookie lasts (web_login.go);
//     on a card's it lasts as long as that server;
//   - a request that changes anything also needs the page's token in a header, which a form or a
//     link on another site cannot send.
//
// That keeps other websites out. It does not keep out other programs or other users of the same
// machine: a browser sends the cookie to any server on 127.0.0.1 whatever its port, and a sign-in
// link is visible in the arguments of the command that opens the browser.

// Embed only page assets; directory test runners and manifests stay out.
//
//go:embed localpage/favicon.svg localpage/*.html localpage/*.css localpage/[a-z]*.js localpage/card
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

	// machine: the cookie and the header token come from this machine's web secret, and a sign-in
	// link is always minted (web_login.go); the in-memory opener, cookie and token are unused.
	machine bool
	stay    bool     // no idle shutdown: the watcher hosts the page for as long as it runs
	by      string   // who serves it, for page.json and `ptln web status`
	lock    *os.File // the page lock the watcher's page holds while it serves (web_server.go)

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
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return newLocalPageOn(ln, false)
}

// newLocalPageOn serves on a loopback listener it is given; machine is the lasting sign-in.
func newLocalPageOn(ln net.Listener, machine bool) (*localPage, error) {
	p := &localPage{mux: http.NewServeMux(), last: time.Now(), ln: ln, machine: machine}
	if !machine {
		var err error
		for _, s := range []*string{&p.opener, &p.cookie, &p.token} {
			if *s, err = localPageSecret(); err != nil {
				_ = ln.Close()
				return nil, err
			}
		}
	}
	files, err := fs.Sub(localPageFiles, "localpage")
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	p.static = http.FileServerFS(files)
	p.port = strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	// The page asks for the header token once it holds the cookie.
	p.read("/api/session", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"token":%q}`+"\n", p.headerToken())
	})
	return p, nil
}

// address is what the command prints and opens: the page, with the one-time token.
func (p *localPage) address() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return "http://127.0.0.1:" + p.port + "/?token=" + p.opener
}

// cookieName: browsers do not keep cookies apart by port, so a card's short-lived server names its
// cookie by its port. The watcher's page keeps one name (web_login.go).
func (p *localPage) cookieName() string {
	if p.machine {
		return webCookieName
	}
	return "ptln_page_" + p.port
}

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
		if !same(r.Header.Get(localPageTokenHeader), p.headerToken()) || (origin != "" && origin != "http://"+r.Host) {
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
	// Before the cookie: a later `ptln web` asks whether this is the server its record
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
	signed := p.webSession(r)
	held, renew, login := signed.held, signed.renew, signed.login
	token := ""
	if r.URL.Path == "/" {
		token = r.URL.Query().Get("token")
	}
	// Where an opened address lands once it is let in: the usage page, or the board when asked.
	landing := "/"
	if r.URL.Path == "/" {
		switch r.URL.Query().Get("to") {
		case "board":
			landing = "/board"
		case "overview":
			landing = "/overview"
		}
	}
	switch {
	case held && token != "" && r.Method == http.MethodGet:
		// The printed address opened again by whoever already holds the cookie: the page, whatever
		// the token is. Only a browser signed in to view takes a fresh token, so that a link from
		// ctrl-\ W lets it decide (web_login.go).
		if p.machine && !signed.decide {
			if ok, decide := takeLocalPageToken(token); ok && decide {
				p.setCookieAs(w, time.Time{}, true)
			}
		}
		http.Redirect(w, r, landing, http.StatusSeeOther)
		return
	case held:
	case token != "" && r.Method != http.MethodGet:
		// A link preview or a prefetch asks with HEAD: it must not use the address up.
		http.Error(w, "refused: open this address with GET", http.StatusMethodNotAllowed)
		return
	case token != "":
		p.mu.Lock()
		ok, decide := same(token, p.opener), false
		if ok {
			p.opener = "" // one use; a card's page never decides
		} else {
			ok, decide = takeLocalPageToken(token) // minted by `ptln web` (localpage_live.go)
		}
		if ok {
			p.last = time.Now()
		}
		p.mu.Unlock()
		if !ok {
			http.Error(w, "refused: this sign-in link was already used, has expired, or is not one `ptln web` made. Run `ptln web` for a new one.", http.StatusForbidden)
			return
		}
		if !p.setCookieAs(w, time.Time{}, decide) {
			http.Error(w, "refused: the page's sign-in secret cannot be used. Remove ~/.partyline/web-secret, then run `ptln web logout` and `ptln web`.", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, landing, http.StatusSeeOther)
		return
	case p.machine && (r.URL.Path == webSignInStyle || r.URL.Path == webSignInIcon) && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		// The sign-in page's stylesheet and icon (web_signin.go): public, and nothing else is served.
		r = r.Clone(r.Context())
		r.URL.Path = r.URL.Path[len("/static"):]
		p.static.ServeHTTP(w, r)
		return
	default:
		p.refuseSignedOut(w, r)
		return
	}
	// A person's request reissues an old cookie with the same sign-in time; the page's own timer
	// does not, so a tab nobody looks at is signed out once the idle limit passes (web_login.go).
	if renew && r.Header.Get(localPageTimerHeader) == "" {
		p.setCookieAs(w, login, signed.decide)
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

// close stops listening and lets the page lock go.
func (p *localPage) close() {
	_ = p.ln.Close()
	if p.lock != nil {
		_ = p.lock.Close()
		p.lock = nil
	}
}

// serve answers requests until ctx ends or, unless the page stays, nobody has asked anything for
// localPageIdle.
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
			idle := !p.stay && time.Since(p.last) > localPageIdle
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
		err := <-done
		p.close()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
