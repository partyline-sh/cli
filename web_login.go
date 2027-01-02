package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The sign-in that lasts, on the page the watcher hosts (web_server.go). One secret per machine
// and person, in ~/.partyline/web-secret (0600), signs the browser's cookie and makes the page's
// header token, so a browser stays signed in across watcher restarts and updates. `ptln web logout`
// replaces the secret, which signs every browser out, and drops sign-in links not yet opened.
//
// What did not change: a sign-in link (a one-time token minted by `ptln web`, localpage_live.go) is
// still the only way to get the cookie, and it works once, within localPageTokenLife; the Host
// check, the header token on every change, the Content-Security-Policy and loopback only all apply
// as before (localpage.go).
//
// What changes in the threat model:
//   - The server is up for as long as Partyline is, so other local programs have a longer-lived
//     target. They still need the cookie or an unused link: without one every route but the
//     liveness probe answers 403.
//   - The cookie is worth more: it lasts webCookieLife from the sign-in (renewals extend only the
//     idle limit, webCookieIdle, and only on a person's request, not the page's timer), rather than
//     one server's run. A browser sends it to every server on 127.0.0.1 whatever the port, so a
//     program of another user that the person browses to on loopback receives it and can use it
//     until it expires or `ptln web logout`. A program running as the same person could read the
//     secret file anyway; that boundary is unchanged.
//   - A link opened by command (open, xdg-open) is visible in that command's process arguments to
//     every local user, for as long as the command runs. That is why links stay short-lived and
//     single-use: one seen there is worth nothing once the browser has used it, or once it expires.

const (
	webCookieName  = "ptln_web"          // one name whatever the port: the page does not move ports on its own
	webCookieLife  = 30 * 24 * time.Hour // from the sign-in; renewals never extend it
	webCookieIdle  = 7 * 24 * time.Hour  // unused for this long, the cookie is refused
	webCookieRenew = 24 * time.Hour      // a cookie issued longer ago is reissued on a person's request
)

func webSecretPath() string { return filepath.Join(stateDir(), "web-secret") }

// webSecret reads this machine's web secret, making it the first time it is asked for.
func webSecret() (string, error) {
	s, err := readWebSecret()
	if !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	fresh, err := localPageSecret()
	if err != nil {
		return "", err
	}
	// Written whole under a name of its own, then linked into place: a second process making it
	// at the same moment reads the first one's, never half of it.
	tmp, err := writeWebSecretTemp(fresh)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, webSecretPath()); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	return readWebSecret()
}

// readWebSecret reads the secret, refusing a file that is not this person's, private and regular.
func readWebSecret() (string, error) {
	path := webSecretPath()
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || !ok || int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("%s must be a private file of yours (0600); remove it and run `ptln web logout`", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if len(s) != 64 || strings.Trim(s, "0123456789abcdef") != "" {
		return "", fmt.Errorf("%s is not a web secret; remove it and run `ptln web logout`", path)
	}
	return s, nil
}

func writeWebSecretTemp(secret string) (string, error) {
	f, err := os.CreateTemp(stateDir(), "web-secret-*.tmp") // 0600
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(secret + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// rotateWebSecret replaces the secret, signing every browser out, and removes the sign-in links
// nobody has opened yet.
func rotateWebSecret() error {
	fresh, err := localPageSecret()
	if err != nil {
		return err
	}
	tmp, err := writeWebSecretTemp(fresh)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, webSecretPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	entries, _ := os.ReadDir(localPageTokensDir())
	for _, e := range entries {
		_ = os.Remove(filepath.Join(localPageTokensDir(), e.Name()))
	}
	return nil
}

// webCookieValue is "<sign-in unix>.<issued unix>.<HMAC of both under the secret>". The HMAC
// binds it to the secret's generation: `ptln web logout` makes every cookie worthless. That form
// signs a browser in to view only.
func webCookieValue(secret string, login, issued time.Time) string {
	return webCookieValueAs(secret, login, issued, false)
}

// webCookieValueAs is webCookieValue for a sign-in that may decide (loop_web_decide.go):
// "<sign-in>.<issued>.d.<HMAC of the three>". The flag is under the HMAC, so a view-only cookie
// cannot be edited into one that decides.
func webCookieValueAs(secret string, login, issued time.Time, decide bool) string {
	l, i := strconv.FormatInt(login.Unix(), 10), strconv.FormatInt(issued.Unix(), 10)
	if decide {
		return l + "." + i + ".d." + localPageProof(secret, "cookie:"+l+":"+i+":d")
	}
	return l + "." + i + "." + localPageProof(secret, "cookie:"+l+":"+i)
}

// webCookieCheck: signed with the secret, signed in within webCookieLife, used within
// webCookieIdle, and dated in neither the future nor the wrong order. renew when it was issued
// more than webCookieRenew ago; login is its sign-in time, which a renewal keeps.
func webCookieCheck(secret, value string, now time.Time) (ok, renew bool, login time.Time) {
	ok, renew, login, _ = webCookieCheckAs(secret, value, now)
	return ok, renew, login
}

// webCookieCheckAs is webCookieCheck that also says whether the sign-in may decide.
func webCookieCheckAs(secret, value string, now time.Time) (ok, renew bool, login time.Time, decide bool) {
	parts := strings.Split(value, ".")
	signed := ""
	switch {
	case secret == "":
		return false, false, time.Time{}, false
	case len(parts) == 3:
		signed = "cookie:" + parts[0] + ":" + parts[1]
	case len(parts) == 4 && parts[2] == "d":
		signed, decide = "cookie:"+parts[0]+":"+parts[1]+":d", true
		parts = []string{parts[0], parts[1], parts[3]}
	default:
		return false, false, time.Time{}, false
	}
	l, errL := strconv.ParseInt(parts[0], 10, 64)
	i, errI := strconv.ParseInt(parts[1], 10, 64)
	if errL != nil || errI != nil || !same(parts[2], localPageProof(secret, signed)) {
		return false, false, time.Time{}, false
	}
	login, issued := time.Unix(l, 0), time.Unix(i, 0)
	skew := 2 * time.Minute
	if issued.Before(login) || login.After(now.Add(skew)) || issued.After(now.Add(skew)) ||
		now.Sub(login) > webCookieLife || now.Sub(issued) > webCookieIdle {
		return false, false, time.Time{}, false
	}
	return true, now.Sub(issued) > webCookieRenew, login, decide
}

// cookieHeld: the request carries this page's cookie; renew when it should be reissued, and the
// sign-in time a reissue keeps.
func (p *localPage) cookieHeld(r *http.Request) (held, renew bool, login time.Time) {
	s := p.webSession(r)
	return s.held, s.renew, s.login
}

// webSignedIn is what a request's cookie says: whether it is signed in, may decide, and which sign-in
// it is (id, for a decision's provenance). A card's short-lived page never decides.
type webSignedIn struct {
	held, renew, decide bool
	login               time.Time
	id                  string
}

func (p *localPage) webSession(r *http.Request) webSignedIn {
	c, err := r.Cookie(p.cookieName())
	if err != nil {
		return webSignedIn{}
	}
	if !p.machine {
		return webSignedIn{held: same(c.Value, p.cookie), id: "page-" + p.port}
	}
	secret, err := readWebSecret()
	if err != nil {
		return webSignedIn{}
	}
	var s webSignedIn
	s.held, s.renew, s.login, s.decide = webCookieCheckAs(secret, c.Value, time.Now())
	if s.held {
		flag := "v"
		if s.decide {
			flag = "d"
		}
		s.id = localPageProof(secret, "session:"+strconv.FormatInt(s.login.Unix(), 10)+":"+flag)[:12]
	}
	return s
}

// setCookie hands the browser a view-only cookie, for a sign-in at login (zero: now); false when
// the secret cannot be read. It expires when the sign-in's 30 days do.
func (p *localPage) setCookie(w http.ResponseWriter, login time.Time) bool {
	return p.setCookieAs(w, login, false)
}

// setCookieAs is setCookie for a sign-in that may decide, or not.
func (p *localPage) setCookieAs(w http.ResponseWriter, login time.Time, decide bool) bool {
	c := &http.Cookie{Name: p.cookieName(), Value: p.cookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if p.machine {
		secret, err := webSecret()
		if err != nil {
			return false
		}
		now := time.Now()
		if login.IsZero() {
			login = now
		}
		c.Value = webCookieValueAs(secret, login, now, decide)
		c.MaxAge = int(time.Until(login.Add(webCookieLife)) / time.Second)
		if c.MaxAge <= 0 {
			return false
		}
	}
	http.SetCookie(w, c)
	return true
}

// headerToken is what a request that changes something carries in localPageTokenHeader; "" when
// there is none to be had, which refuses every change.
func (p *localPage) headerToken() string {
	if !p.machine {
		return p.token
	}
	secret, err := readWebSecret()
	if err != nil {
		return ""
	}
	return localPageProof(secret, "token")
}
