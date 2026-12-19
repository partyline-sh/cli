package main

import (
	"net/http"
	"strings"
)

// What a browser without the sign-in cookie is shown on the watcher's page: how to get a sign-in
// link, in the page's own styling. It holds nothing secret and runs no script, and the policy is
// the page's (localPagePolicy): its only style is ui.css, which is served before the cookie for
// that reason. An API route, and a card's short-lived server, keep the one-line refusal.

// Only these two static assets are available before sign-in.
const webSignInIcon = "/static/favicon.svg"
const webSignInStyle = "/static/ui.css"

const webSignInPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<title>Partyline · Sign in</title>
<link rel="icon" type="image/svg+xml" href="/static/favicon.svg">
<link rel="stylesheet" href="/static/ui.css">
</head>
<body>
<main class="shell">
  <header class="page-header">
    <div>
      <div class="eyebrow">Partyline · Web page</div>
      <h1>Sign in<span class="title-dot">.</span></h1>
      <p class="host-meta">This browser is not signed in to the Partyline page on this machine.</p>
    </div>
  </header>
  <section class="panel">
    <div class="panel-header">
      <div>
        <h2>Open a sign-in link</h2>
        <p>Any one of these opens the page signed in. Each makes a new one-time link.</p>
      </div>
    </div>
    <div class="panel-body">
      <ul>
        <li>In Partyline, press <span class="chip">ctrl-\</span> for the menu, then <span class="chip">⇧W</span> (shift-w). It opens your default browser.</li>
        <li>In the menu bar tray, choose <span class="chip">Open web page</span>.</li>
        <li>In a terminal, run <span class="chip">ptln web</span>. It opens your default browser.</li>
        <li>For another browser, run <span class="chip">ptln web --print</span> and paste the link it prints. The link works once, within 3 minutes.</li>
      </ul>
    </div>
    <div class="panel-footer">
      <span>Once signed in, this browser stays signed in for 30 days.</span>
      <span><span class="chip">ptln web logout</span> signs every browser out.</span>
    </div>
  </section>
  <footer class="page-footer"><span>Partyline · served on this machine only</span></footer>
</main>
</body>
</html>
`

// refuseSignedOut answers a request without the cookie: the sign-in page for a page a browser
// asks for, the one-line refusal for an API route or a file.
func (p *localPage) refuseSignedOut(w http.ResponseWriter, r *http.Request) {
	page := p.machine && (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		!strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/static/")
	if !page {
		http.Error(w, "refused: sign in with the link `ptln web` opens or prints", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(webSignInPage))
	}
}
