package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/net/html"
)

func cardFixture(t *testing.T, r cardRequest) *cardDoc {
	t.Helper()
	if r.Title == "" {
		r.Title = "A card"
	}
	d, err := r.accept()
	if err != nil {
		t.Fatalf("card refused: %v", err)
	}
	return d
}

// cardSeams replaces everything that would open a window, a browser or a tmux popup.
func cardSeams(t *testing.T, display string) (opened chan string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	prevPresent, prevOwner, prevDisplay, prevBrowser := cardPresent, cardOwner, cardDisplay, cardBrowser
	t.Cleanup(func() {
		cardPresent, cardOwner, cardDisplay, cardBrowser = prevPresent, prevOwner, prevDisplay, prevBrowser
	})
	opened = make(chan string, 4)
	cardPresent = func(ctx context.Context, pane string, p panelPresentation) (string, error) {
		answer, _, err := cardPanel(ctx, pane, panelOwner{}, p)
		return answer, err
	}
	cardOwner = func(string) (panelOwner, error) { return panelOwner{}, nil }
	cardDisplay = func() string { return display }
	cardBrowser = func(address string) { opened <- address }
	return opened
}

// cardTab is the browser's side of a served card, played by an HTTP client: it holds exactly the
// cookie the token exchange handed out and the header token the page would fetch.
type cardTab struct {
	t      *testing.T
	base   string
	cookie *http.Cookie
	token  string
	client *http.Client
}

func openCardTab(t *testing.T, address string) *cardTab {
	t.Helper()
	tab := &cardTab{t: t, base: address[:strings.Index(address, "/?token=")],
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	res, err := tab.client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || len(res.Cookies()) != 1 {
		t.Fatalf("token exchange: status %d, cookies %v", res.StatusCode, res.Cookies())
	}
	tab.cookie = res.Cookies()[0]
	_, body := tab.do(http.MethodGet, "/api/session", "", true)
	var session struct{ Token string }
	if err := json.Unmarshal([]byte(body), &session); err != nil || session.Token == "" {
		t.Fatalf("session: %q", body)
	}
	tab.token = session.Token
	return tab
}

func (tab *cardTab) do(method, path, body string, token bool) (*http.Response, string) {
	tab.t.Helper()
	req, err := http.NewRequest(method, tab.base+path, strings.NewReader(body))
	if err != nil {
		tab.t.Fatal(err)
	}
	if tab.cookie != nil {
		req.AddCookie(tab.cookie)
	}
	if token {
		req.Header.Set(localPageTokenHeader, tab.token)
	}
	res, err := tab.client.Do(req)
	if err != nil {
		tab.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

// page is the host document and the policy it was served under.
func (tab *cardTab) page() (cardHostData, string) {
	tab.t.Helper()
	res, body := tab.do(http.MethodGet, "/", "", false)
	if res.StatusCode != http.StatusOK {
		tab.t.Fatalf("card page: status %d: %s", res.StatusCode, body)
	}
	return cardHostDataIn(tab.t, body), res.Header.Get("Content-Security-Policy")
}

func cardHostDataIn(t *testing.T, page string) cardHostData {
	t.Helper()
	m := regexp.MustCompile(`(?s)<script type="application/json" id="card-data">(.*?)</script>`).FindStringSubmatch(page)
	var data cardHostData
	if m == nil || json.Unmarshal([]byte(m[1]), &data) != nil {
		t.Fatalf("no card data in the host page")
	}
	return data
}

func (tab *cardTab) event(e cardEvent) int {
	tab.t.Helper()
	b, _ := json.Marshal(e)
	res, _ := tab.do(http.MethodPost, "/api/card/event", string(b), true)
	return res.StatusCode
}

// cardScriptsIn reads a whole document the way a browser does and returns each inline script.
func cardScriptsIn(t *testing.T, document string) []string {
	t.Helper()
	root, err := html.Parse(strings.NewReader(document))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "script" {
			text := ""
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				text += c.Data
			}
			out = append(out, text)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(root)
	return out
}

func cardPolicyParts(t *testing.T, policy string) map[string][]string {
	t.Helper()
	parts := map[string][]string{}
	for _, d := range strings.Split(policy, ";") {
		f := strings.Fields(d)
		if len(f) == 0 {
			t.Fatalf("empty directive in %q", policy)
		}
		if _, twice := parts[f[0]]; twice {
			t.Fatalf("directive %s twice in %q", f[0], policy)
		}
		parts[f[0]] = f[1:]
	}
	return parts
}

// The seal: the card document's policy is exactly the plan's, and names only the inline scripts
// that were present when the card arrived.
func TestCardCSPAllowsOnlyHashedInlineScripts(t *testing.T) {
	// Known vectors: what a browser computes for these exact script texts.
	for text, want := range map[string]string{
		"alert('Hello, world.');": "'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng='",
		"":                        "'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='",
	} {
		if got := cardHash("sha256", text); got != want {
			t.Errorf("hash of %q = %s, want %s", text, got, want)
		}
	}
	if got, want := cardHash("sha384", "alert('Hello, world.');"), "'sha384-H8BRh8j48O9oYatfu5AZzq6A9RINhZO5H16dQZngK7T62em8MUt1FLm52t+eX6xO'"; got != want {
		t.Errorf("sha384 = %s, want %s", got, want)
	}

	first := "alert('Hello, world.');"
	second := "\n  var a = 1 < 2 && \"</div>\";\n\tcard.setAnswer('n', '&amp;');  \n"
	d := cardFixture(t, cardRequest{Body: "<p>one</p><script>" + first + "</script><div><SCRIPT type=\"text/javascript\">" + second + "</SCRIPT></div><script>" + first + "</script>"})
	if !slices.Equal(d.Scripts, []string{first, second, first}) {
		t.Fatalf("scripts read as %q", d.Scripts)
	}
	policy := cardFramePolicy(d.Scripts)
	want := "default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src " +
		cardHash("sha256", cardBridge()) + " 'sha256-qznLcsROx4GACP2dm0UCKCzCG+HiZ1guq6ZZDob/Tng=' " + cardHash("sha256", second)
	if policy != want {
		t.Fatalf("card policy\n got %s\nwant %s", policy, want)
	}
	parts := cardPolicyParts(t, policy)
	if len(parts) != 4 || !slices.Equal(parts["default-src"], []string{"'none'"}) || !slices.Equal(parts["img-src"], []string{"data:"}) || !slices.Equal(parts["style-src"], []string{"'unsafe-inline'"}) {
		t.Fatalf("directives %v", parts)
	}
	for _, source := range parts["script-src"] {
		if !regexp.MustCompile(`^'sha256-[A-Za-z0-9+/]{43}='$`).MatchString(source) {
			t.Errorf("script-src carries %q: only SHA-256 hashes belong there", source)
		}
	}
	for _, absent := range []string{"connect-src", "frame-src", "form-action", "base-uri", "unsafe-eval", "unsafe-hashes", "strict-dynamic", "nonce-", "http", "*", "'self'", "blob:", "filesystem:"} {
		if strings.Contains(policy, absent) {
			t.Errorf("card policy contains %q", absent)
		}
	}

	// The framed document: the policy comes before anything of the card's, and every script the
	// browser will find in it is one the policy names, by the exact text between its tags.
	frame := cardFrameDocument(d, "viewer")
	meta := `<meta http-equiv="Content-Security-Policy" content="` + policy + `">`
	if at := strings.Index(frame, meta); at < 0 || at > strings.Index(frame, "<style>") || at > strings.Index(frame, "<script>") || at > strings.Index(frame, d.Body) {
		t.Fatalf("the policy is not first in the card document")
	}
	found := cardScriptsIn(t, frame)
	if !slices.Equal(found, []string{cardBridge(), first, second, first}) {
		t.Fatalf("a browser would find %d scripts: %q", len(found), found)
	}
	for _, text := range found {
		if !slices.Contains(parts["script-src"], cardHash("sha256", text)) {
			t.Errorf("script %q would be refused", text)
		}
	}

	// A script whose text is altered after hashing does not run: the policy does not name it.
	for _, altered := range []string{first + " ", " " + first, strings.Replace(first, "Hello", "hello", 1), first + "\n", "card.setAnswer('x','y')"} {
		if strings.Contains(policy, cardHash("sha256", altered)) {
			t.Errorf("altered script %q is named by the policy", altered)
		}
	}
	changed := strings.Replace(frame, first, strings.Replace(first, "Hello", "Goodbye", 1), 1)
	for _, text := range cardScriptsIn(t, changed) {
		if strings.Contains(text, "Goodbye") && slices.Contains(parts["script-src"], cardHash("sha256", text)) {
			t.Errorf("a script changed after hashing is still named")
		}
	}
	// The bridge takes the WebRTC constructors away before any card script runs.
	if bridge := cardBridge(); !strings.Contains(bridge, "'RTCPeerConnection'") || strings.Index(bridge, "'RTCPeerConnection'") > strings.Index(bridge, "function setAnswer") {
		t.Errorf("the bridge does not remove RTCPeerConnection first")
	}
	// A card with no script names the bridge and nothing else.
	if p := cardFramePolicy(nil); p != "default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src "+cardHash("sha256", cardBridge()) {
		t.Errorf("scriptless policy %q", p)
	}
	// CRLF is read as LF before hashing, as the browser does.
	crlf := cardFixture(t, cardRequest{Body: "<script>a();\r\nb();\rc();</script>"})
	if !slices.Equal(crlf.Scripts, []string{"a();\nb();\nc();"}) {
		t.Errorf("line ends: %q", crlf.Scripts)
	}

	// The host page names the same scripts by SHA-384 and never by SHA-256, so no integrity
	// attribute satisfies both policies and a script cannot be fetched by address (card_page.go).
	// It names the card's scripts only in the viewer, the one place they run.
	for _, channel := range []string{"viewer", "served", "file"} {
		served := channel == "served"
		host := cardPolicyParts(t, cardHostPolicy(d, channel))
		want := []string{cardHash("sha384", cardHostScript()), cardHash("sha384", cardBridge())}
		if channel == "viewer" {
			want = append(want, cardHash("sha384", first), cardHash("sha384", second))
		}
		if !slices.Equal(host["script-src"], want) {
			t.Errorf("%s: host script-src %v", channel, host["script-src"])
		}
		if !slices.Equal(host["default-src"], []string{"'none'"}) || host["frame-src"] != nil || host["child-src"] != nil {
			t.Errorf("host policy lets the frame load something: %v", host)
		}
		if _, ok := host["connect-src"]; ok != served {
			t.Errorf("host connect-src present=%v, served=%v", ok, served)
		}
		// WebRTC is covered by no fetch directive. The directive stays for the browsers that know
		// it; Chrome does not, and the browser path is protected by running no card script.
		if !slices.Equal(host["webrtc"], []string{"'block'"}) {
			t.Errorf("host policy does not block WebRTC: %v", host)
		}
	}
	page := cardHostDocument(d, nil, 1, "viewer")
	scripts := cardScriptsIn(t, page)
	if len(scripts) != 2 || scripts[1] != cardHostScript() {
		t.Fatalf("host page scripts: %d", len(scripts))
	}
	if !strings.Contains(page, `content="`+cardHostPolicy(d, "viewer")+`"`) {
		t.Errorf("host page does not carry its policy")
	}
	if data := cardHostDataIn(t, page); data.Document != frame {
		t.Errorf("the host page frames a different document")
	}
}

func cardHasElement(t *testing.T, fragment string, match func(*html.Node) bool) bool {
	t.Helper()
	root, err := html.Parse(strings.NewReader("<!doctype html><html><head></head><body>" + fragment + "</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	var visit func(*html.Node) bool
	visit = func(n *html.Node) bool {
		if n.Type == html.ElementNode && match(n) {
			return true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if visit(c) {
				return true
			}
		}
		return false
	}
	return visit(root)
}

// The seal: <meta http-equiv=refresh> and <base> never reach the frame, however they are written.
func TestCardBodyStripsRefreshAndBase(t *testing.T) {
	stripped := func(n *html.Node) bool { return cardStripped(n) }
	for _, body := range []string{
		`<meta http-equiv="refresh" content="0;url=//elsewhere.example/">ok`,
		`<META HTTP-EQUIV=REFRESH CONTENT="1">ok`,
		`<meta content="0;url=x" http-equiv='Refresh'>ok`,
		`<meta http-equiv=" refresh ">ok`,
		"<meta\nhttp-equiv\t=\nrefresh>ok",
		`<meta name=x http-equiv=refresh/>ok`,
		`<div><p><meta http-equiv=refresh content=0></p></div>ok`,
		`<base href="//elsewhere.example/">ok`,
		`<BASE HREF=x>ok`,
		`<base target=_top>ok`,
		`<base>ok`,
		`<table><tr><td><base href=x><meta http-equiv=refresh></td></tr></table>ok`,
		`<table><base href=x><meta http-equiv=refresh content=0></table>ok`,
		`<svg><base href=x></base><meta http-equiv=refresh></meta></svg>ok`,
		`<math><mtext><base href=x><meta http-equiv=refresh></mtext></math>ok`,
		`<template><base href=x><meta http-equiv=refresh></template>ok`,
		`<p>ok<base href=x`,
		`<p>ok<meta http-equiv=refresh content="0`,
		`<p>ok</p><base href=x><base href=y><meta http-equiv=refresh><meta http-equiv=refresh>`,
		`</body></html><base href=x><meta http-equiv=refresh>ok`,
		`<noscript><base href=x></noscript>ok<base href=y>`,
		`<select><option><base href=x><meta http-equiv=refresh></select>ok`,
	} {
		out, _, _, err := cardBody(body)
		if err != nil {
			// Refusing is safe too, but these are all readable.
			t.Errorf("%q refused: %v", body, err)
			continue
		}
		if cardHasElement(t, out, stripped) {
			t.Errorf("%q\n  left a stripped element in %q", body, out)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("%q lost its content: %q", body, out)
		}
	}
	// Other meta elements stay, and nothing else is sanitised: the sandbox and policy are the boundary.
	out, _, _, err := cardBody(`<meta name="x" content="y"><meta http-equiv="x-ua-compatible" content="z"><a href="//elsewhere.example/" onclick="x()">a</a><iframe src="//elsewhere.example/"></iframe><form action="//elsewhere.example/"><input name=q></form>`)
	if err != nil || !strings.Contains(out, `name="x"`) || !strings.Contains(out, "x-ua-compatible") || !strings.Contains(out, "onclick") || !strings.Contains(out, "<iframe") || !strings.Contains(out, "<form") {
		t.Errorf("kept content changed: %q, %v", out, err)
	}
	// The same words where they are text, not elements, are left exactly as written.
	for _, body := range []string{
		`<!-- <base href=x> <meta http-equiv=refresh> <script>no()</script> -->ok`,
		`<textarea name=t><base href=x><meta http-equiv=refresh><script>no()</script></textarea>ok`,
		`<script>var s = "<base href=x><meta http-equiv=refresh>";</script>ok`,
		`<style>/* <base href=x> */</style>ok`,
		`<title><base href=x></title>ok`,
		`<xmp><base href=x></xmp>ok`,
	} {
		out, scripts, _, err := cardBody(body)
		if err != nil {
			t.Errorf("%q refused: %v", body, err)
			continue
		}
		if cardHasElement(t, out, stripped) {
			t.Errorf("%q: text became an element in %q", body, out)
		}
		if strings.Contains(body, "no()") && len(scripts) != 0 {
			t.Errorf("%q: a script inside text was read as a script: %q", body, scripts)
		}
		if !strings.Contains(out, "base href=x") {
			t.Errorf("%q: the text was changed: %q", body, out)
		}
	}
	// Scripts where a browser finds them, and only there.
	for body, want := range map[string][]string{
		`<script>a()</script>`:                                      {"a()"},
		`<ScRiPt>a()</sCrIpT>`:                                      {"a()"},
		`<script type=module>a()</script>`:                          {"a()"},
		`<script>a()`:                                               {"a()"},
		`<script>"<!--<script>"</script>b()</script>`:               {`"<!--<script>"</script>b()`},
		`<script><!-- a() --></script>`:                             {"<!-- a() -->"},
		`<div><script>a()</script><script>b()</script></div>`:       {"a()", "b()"},
		`<svg><script>a()</script></svg>`:                           {"a()"},
		`<svg><script>a(1 &lt; 2)</script></svg>`:                   {"a(1 < 2)"},
		`<template><script>a()</script></template>`:                 {"a()"},
		`<table><script>a()</script></table>`:                       {"a()"},
		`<select><script>a()</script></select>`:                     {"a()"},
		`<script></script><script>  </script>`:                      {"  "},
		`<p title="<script>no()</script>">x</p>`:                    nil,
		`<iframe><script>no()</script></iframe>`:                    nil,
		`<noscript><script>no()</script></noscript>`:                nil,
		`<script>a()</script><!--<script>no()</script>-->`:          {"a()"},
		`<script>a()</script><textarea><script>no()</script>`:       {"a()"},
		`<script>a()</script><plaintext><script>no()</script>`:      {"a()"},
		`<script>a()</script><noembed><script>no()</script>`:        {"a()"},
		`<script>a()</script><style><script>no()</script></style>`:  {"a()"},
		`<script>a()</script><title><script>no()</script></title>`:  {"a()"},
		`<script>a()</script><xmp><script>no()</script></xmp>`:      {"a()"},
		`<script>a()</script><noframes><script>no()</script>`:       {"a()"},
		`<script>a()</script><!-- --!><script>b()</script>`:         {"a()", "b()"},
		`<script>a()</script><!--><script>b()</script>`:             {"a()", "b()"},
		`<script>a()</script><![CDATA[<script>no()</script>]]>`:     {"a()"},
		`<svg><![CDATA[<script>no()</script>]]></svg>`:              nil,
		`<script>a()</script><math><mi><script>b()</script></math>`: {"a()", "b()"},
	} {
		out, scripts, _, err := cardBody(body)
		if err != nil {
			if err != errCardUnstable {
				t.Errorf("%q: %v", body, err)
			}
			continue // refused rather than guessed at
		}
		if !slices.Equal(scripts, want) {
			t.Errorf("%q: scripts %q, want %q", body, scripts, want)
		}
		// What is framed is the written form: a browser reading it finds exactly those scripts.
		got := cardScriptsIn(t, "<!doctype html><html><head></head><body>"+out+"</body></html>")
		got = slices.DeleteFunc(got, func(s string) bool { return s == "" })
		if !slices.Equal(got, want) {
			t.Errorf("%q: written as %q, where a browser finds %q, want %q", body, out, got, want)
		}
	}
	// Refused, with a reason an agent can act on.
	deep := strings.Repeat("<div>", cardDepthLimit+2)
	many := ""
	for i := 0; i <= cardScriptLimit; i++ {
		many += fmt.Sprintf("<script>s%d()</script>", i)
	}
	for body, reason := range map[string]string{
		`<script src="//elsewhere.example/x.js"></script>`: "inline",
		`<script SRC=x>a()</script>`:                       "inline",
		`<svg><script href="x"></script></svg>`:            "inline",
		`<svg><script xlink:href="x"></script></svg>`:      "inline",
		"a\x00b":                             "NUL",
		"a\xffb":                             "UTF-8",
		deep:                                 "deeper",
		many:                                 "at most",
		"":                                   "1 byte",
		strings.Repeat("x", cardBodyLimit+1): "256 KiB",
	} {
		if _, err := (cardRequest{Title: "t", Body: body}).accept(); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("body %.40q: error %v, want one naming %q", body, err, reason)
		}
	}
}

// The seal, where the frame is built: the sandbox is allow-scripts alone, the card is loaded with
// srcdoc, card text never becomes host markup, and every message passes the validator.
func TestCardFrameIsSandboxedSrcdoc(t *testing.T) {
	host := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(cardFile("host.js"), ""), "")
	if strings.Count(host, "setAttribute('sandbox', 'allow-scripts')") != 1 || strings.Count(host, "sandbox") != 1 {
		t.Errorf("the frame's sandbox is not exactly allow-scripts")
	}
	if !strings.Contains(host, "view.srcdoc = data.document") || strings.Contains(host, ".src =") || strings.Contains(host, "'src'") {
		t.Errorf("the frame is not loaded with srcdoc alone")
	}
	for _, never := range []string{"allow-same-origin", "allow-forms", "allow-popups", "allow-top-navigation", "allow-modals", "allow-downloads", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function"} {
		if strings.Contains(host, never) || strings.Contains(cardFile("host.html"), never) {
			t.Errorf("the host page uses %s", never)
		}
	}
	if !strings.Contains(host, "event.source !== view.contentWindow") || !strings.Contains(host, "var message = cardMessage(event.data);\n    if (!message) return;") {
		t.Errorf("the host page reads a message before validating it")
	}
	if strings.Count(host, "addEventListener('message'") != 1 || strings.Contains(host, "event.data.") {
		t.Errorf("the host page reads message data outside the validator")
	}
	// The comment that states the boundary is where the frame is built, so nobody loosens it.
	for _, name := range []string{"host.js"} {
		for _, said := range []string{"THE SEAL", "allow-same-origin", "default-src 'none'", "Do not loosen"} {
			if !strings.Contains(cardFile(name), said) {
				t.Errorf("%s no longer states the seal (%q)", name, said)
			}
		}
	}
	// Our own scripts and styles cannot end the element they are inlined in, and a card that
	// contains a placeholder or a closing tag changes nothing outside its data.
	for _, name := range []string{"host.js", "validate.js", "bridge.js"} {
		if strings.Contains(strings.ToLower(cardFile(name)), "</script") {
			t.Errorf("%s contains a closing script tag", name)
		}
	}
	for _, name := range []string{"host.css", "card.css"} {
		if strings.Contains(strings.ToLower(cardFile(name)), "</style") {
			t.Errorf("%s contains a closing style tag", name)
		}
	}
	d := cardFixture(t, cardRequest{Title: "</script><script>alert(1)</script>{{SCRIPT}}", Body: `<p>{{SCRIPT}}{{POLICY}}</p></script><script>x()</script><!-- </script> -->`})
	page := cardHostDocument(d, map[string]string{"n": "</script><script>alert(2)</script>"}, 1, "viewer")
	if scripts := cardScriptsIn(t, page); len(scripts) != 2 || scripts[1] != cardHostScript() || strings.Contains(scripts[1], "{{") {
		t.Errorf("card text escaped its data block: %d scripts", len(scripts))
	}
	if data := cardHostDataIn(t, page); data.Title != d.Title || data.Kept["n"] == "" || !strings.Contains(data.Document, "{{SCRIPT}}{{POLICY}}") {
		t.Errorf("card data did not survive: %+v", data.Title)
	}
}

// The seal: the host page accepts ready, size and answers, strings only, bounded, and drops the rest.
// The validator is JavaScript (localpage/card/validate.js), tested as a pure function with node;
// Go looks a second time at what the page reports, and that is tested here too.
func TestCardHostDropsUnknownOrOversizedMessages(t *testing.T) {
	if node, err := exec.LookPath("node"); err == nil {
		out, err := exec.Command(node, "--test", "localpage/card/_validate.test.mjs", "localpage/card/_bridge.test.mjs").CombinedOutput()
		if err != nil {
			t.Fatalf("node --test localpage/card/_validate.test.mjs localpage/card/_bridge.test.mjs: %v\n%s", err, out)
		}
	} else {
		t.Log("node is not installed here: the JavaScript validator was not run, only Go's second look")
	}
	long := strings.Repeat("x", cardAnswerValue+1)
	many := map[string]string{}
	for i := 0; i <= cardAnswerLimit; i++ {
		many[fmt.Sprint("n", i)] = ""
	}
	manyJSON, _ := json.Marshal(many)
	for _, line := range []string{
		`{"event":"ready","rev":1}`,
		`{"event":"closed","rev":1}`,
		`{"event":"result","rev":2,"action":"ok","answers":{"plan":"b","notes":""}}`,
		`{"event":"result","rev":2,"action":"ok","answers":{},"unresponsive":true}`,
		`{"event":"kept","rev":1,"answers":{"n":"` + long[1:] + `"}}`,
	} {
		if _, ok := cardEventFrom([]byte(line)); !ok {
			t.Errorf("dropped %.60s", line)
		}
	}
	for _, line := range []string{
		``, `null`, `[]`, `"ready"`, `{}`, `{"event":""}`, `{"event":"press"}`, `{"event":"action","action":"ok"}`, `{"event":"READY"}`,
		`{"event":"ready","extra":1}`, `{"event":"result","action":"ok","answers":{"n":1}}`, `{"event":"result","action":"ok","answers":{"n":null}}`,
		`{"event":"result","action":"ok","answers":{"n":["a"]}}`, `{"event":"result","action":"ok","answers":["a"]}`, `{"event":"result","action":["ok"]}`,
		`{"event":"result","rev":"1"}`, `{"event":"result","answers":{"":"x"}}`,
		`{"event":"result","answers":{"n":"` + long + `"}}`, `{"event":"result","answers":{"` + strings.Repeat("n", cardAnswerName+1) + `":""}}`,
		`{"event":"result","answers":` + string(manyJSON) + `}`,
		`{"event":"result","answers":{"n":"` + strings.Repeat("x", cardEventLimit) + `"}}`,
	} {
		if e, ok := cardEventFrom([]byte(line)); ok {
			t.Errorf("accepted %.80s as %+v", line, e.Event)
		}
	}
}

// A note card through the local page: served under the host policy, behind the page server's
// token, cookie and Host rules, and gone when the tab says it closed.
func TestCardNoteThroughTheLocalPage(t *testing.T) {
	opened := cardSeams(t, "browser")
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	body := `<h2>Timings</h2><script>card.setAnswer('seen', 'yes')</script>`
	answer, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "Test timings", Body: body}})
	if err != nil || answer != `{"status":"queued","display":"browser","detail":"`+cardScriptsNotRun+`"}` {
		t.Fatalf("show card: %q, %v", answer, err)
	}
	address := <-opened
	if !strings.HasPrefix(address, "http://127.0.0.1:") {
		t.Fatalf("opened %q", address)
	}
	base := address[:strings.Index(address, "/?token=")]
	for _, path := range []string{"/", "/api/card/poll", "/api/session"} {
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s without the cookie: status %d", path, res.StatusCode)
		}
	}
	tab := openCardTab(t, address)
	data, policy := tab.page()
	d := cardFixture(t, cardRequest{Title: "Test timings", Body: body})
	if policy != cardHostPolicy(d, "served") || data.Title != "Test timings" || data.Channel != "served" || data.Document != cardFrameDocument(d, "served") || len(data.Actions) != 0 {
		t.Fatalf("served page: policy %q, data %+v", policy, data.Title)
	}
	// In a browser the card's script is not in the framed document: the bridge is its only script.
	if found := cardScriptsIn(t, data.Document); !slices.Equal(found, []string{cardBridge()}) || strings.Contains(data.Document, "setAnswer('seen'") {
		t.Fatalf("the served card carries scripts %q", found)
	}
	for _, h := range []string{"X-Content-Type-Options", "Referrer-Policy", "Cross-Origin-Resource-Policy"} {
		if res, _ := tab.do(http.MethodGet, "/", "", false); res.Header.Get(h) == "" {
			t.Errorf("card page lacks %s", h)
		}
	}
	if res, body := tab.do(http.MethodGet, "/api/card/poll", "", false); res.StatusCode != http.StatusOK || strings.TrimSpace(body) != `{"rev":1}` {
		t.Errorf("poll: %d %q", res.StatusCode, body)
	}
	// An event needs the page's token; one that is not a card event is refused.
	b, _ := json.Marshal(cardEvent{Event: "closed", Rev: 1})
	if res, _ := tab.do(http.MethodPost, "/api/card/event", string(b), false); res.StatusCode != http.StatusForbidden {
		t.Errorf("event without the token: %d", res.StatusCode)
	}
	if res, _ := tab.do(http.MethodPost, "/api/card/event", `{"event":"press"}`, true); res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown event: %d", res.StatusCode)
	}
	if res, _ := tab.do(http.MethodPost, "/api/card/bye", "wrong", false); res.StatusCode != http.StatusForbidden {
		t.Errorf("goodbye without the token: %d", res.StatusCode)
	}
	if status := tab.event(cardEvent{Event: "closed", Rev: 1}); status != http.StatusNoContent {
		t.Fatalf("closed: %d", status)
	}
	// The window is gone: the slot is free again and the server stops.
	deadline := time.Now().Add(5 * time.Second)
	for len(desk.slots) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the card did not end after it was closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		res, err := http.Get(base + "/")
		if err != nil {
			break
		}
		res.Body.Close()
		if time.Now().After(deadline) {
			t.Fatal("the page server outlived its card")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Update in place: a card sent again with the id of an open card replaces it in the same window,
// and the answers the person had given come with it.
func TestCardUpdateKeepsAnswers(t *testing.T) {
	opened := cardSeams(t, "browser")
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	type reply struct {
		text string
		err  error
	}
	ask := func(card cardRequest) chan reply {
		done := make(chan reply, 1)
		go func() {
			text, err := desk.askCard(t.Context(), panelQuestion{Kind: "card", Card: &card})
			done <- reply{text, err}
		}()
		return done
	}
	actions := []cardAction{{ID: "ok", Label: "OK"}}
	first := ask(cardRequest{ID: "plan", Title: "Plan, first draft", Actions: actions, Body: `<input name="who"><textarea name="old"></textarea><script>one()</script>`})
	tab := openCardTab(t, <-opened)
	if data, _ := tab.page(); data.Rev != 1 || len(data.Kept) != 0 {
		t.Fatalf("first version: rev %d, kept %v", data.Rev, data.Kept)
	}
	if _, body := tab.do(http.MethodGet, "/api/card/poll", "", false); strings.TrimSpace(body) != `{"rev":1}` {
		t.Fatalf("poll %q", body)
	}
	// A report of answers nobody asked for is refused: the card has not been replaced.
	if status := tab.event(cardEvent{Event: "kept", Rev: 1, Answers: cardStrings{"who": "x"}}); status != http.StatusConflict {
		t.Fatalf("kept before any replacement: %d", status)
	}

	second := ask(cardRequest{ID: "plan", Title: "Plan, second draft", Actions: []cardAction{{ID: "ship", Label: "Ship it"}}, Body: `<h2>Second</h2><input name="who"><input name="fresh"><script>two()</script>`})
	// The call that waited for the first version is told it was replaced. No second window opens.
	if r := <-first; r.err != nil || r.text != `{"status":"replaced"}` {
		t.Fatalf("replaced call: %q, %v", r.text, r.err)
	}
	if _, body := tab.do(http.MethodGet, "/api/card/poll", "", false); strings.TrimSpace(body) != `{"rev":2}` {
		t.Fatalf("poll after the replacement %q", body)
	}
	// A press on the first version, arriving late, is not an answer to the second.
	if status := tab.event(cardEvent{Event: "result", Rev: 1, Action: "ok"}); status != http.StatusConflict {
		t.Fatalf("stale press: %d", status)
	}
	// The page reports the answers as they stand, then loads the second version with them.
	if status := tab.event(cardEvent{Event: "kept", Rev: 1, Answers: cardStrings{"who": "Sam", "old": "no longer asked"}}); status != http.StatusNoContent {
		t.Fatalf("kept: %d", status)
	}
	data, policy := tab.page()
	d2 := cardFixture(t, cardRequest{ID: "plan", Title: "Plan, second draft", Body: `<h2>Second</h2><input name="who"><input name="fresh"><script>two()</script>`})
	if data.Rev != 2 || data.Title != "Plan, second draft" || data.Kept["who"] != "Sam" || len(data.Actions) != 1 || data.Actions[0].ID != "ship" {
		t.Fatalf("second version: %+v kept %v", data.Title, data.Kept)
	}
	// The next version is sealed as itself: its own scripts, and not the first one's.
	if policy != cardHostPolicy(d2, "served") || !strings.Contains(data.Document, cardFramePolicy(nil)) || !strings.Contains(data.Document, "<h2>Second</h2>") ||
		strings.Contains(data.Document, "two()") || strings.Contains(policy, strings.Trim(cardHash("sha384", "one()"), "'")) {
		t.Fatalf("second version's policy %q", policy)
	}
	select {
	case address := <-opened:
		t.Fatalf("a second window was opened: %s", address)
	case r := <-second:
		t.Fatalf("the second call ended early: %q", r.text)
	case <-time.After(150 * time.Millisecond):
	}
	// The first version's action is no longer one the card offers.
	tab.event(cardEvent{Event: "result", Rev: 2, Action: "ok"})
	select {
	case r := <-second:
		t.Fatalf("the first version's action answered the second: %q", r.text)
	case <-time.After(150 * time.Millisecond):
	}
	// A note with the same id replaces it again and returns at once; the waiting call is told.
	answer, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{ID: "plan", Title: "Plan, as a note", Body: `<input name="who">`}})
	if err != nil || answer != `{"status":"updated","display":"browser"}` {
		t.Fatalf("note update: %q, %v", answer, err)
	}
	if r := <-second; r.text != `{"status":"replaced"}` {
		t.Fatalf("second call: %q", r.text)
	}
	tab.event(cardEvent{Event: "kept", Rev: 2, Answers: cardStrings{"who": "Sam, edited"}})
	if data, _ := tab.page(); data.Rev != 3 || data.Kept["who"] != "Sam, edited" || len(data.Actions) != 0 {
		t.Fatalf("third version: rev %d kept %v", data.Rev, data.Kept)
	}
	// And a version that asks again gets the answer.
	third := ask(cardRequest{ID: "plan", Title: "Plan, final", Actions: actions, Body: `<input name="who">`})
	for {
		if _, body := tab.do(http.MethodGet, "/api/card/poll", "", false); strings.TrimSpace(body) == `{"rev":4}` {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tab.event(cardEvent{Event: "kept", Rev: 3, Answers: cardStrings{"who": "Sam, edited"}})
	tab.page()
	tab.event(cardEvent{Event: "result", Rev: 4, Action: "ok", Answers: cardStrings{"who": "Sam, edited"}})
	if r := <-third; r.err != nil || r.text != `{"action":"ok","answers":{"who":"Sam, edited"},"display":"browser"}` {
		t.Fatalf("final answer: %q, %v", r.text, r.err)
	}
	if len(opened) != 0 {
		t.Fatal("an update opened another window")
	}
	// Once the card is answered its id is free: the same id opens a new window, with nothing kept.
	again := ask(cardRequest{ID: "plan", Title: "Plan, later", Actions: actions, Body: `<input name="who">`})
	tab = openCardTab(t, <-opened)
	if data, _ := tab.page(); data.Rev != 1 || len(data.Kept) != 0 || data.Title != "Plan, later" {
		t.Fatalf("a new window kept old answers: %v", data.Kept)
	}
	// Cards without an id, or with another id, never replace one another.
	for _, card := range []cardRequest{{ID: "other", Title: "Other", Actions: actions, Body: `<p>x</p>`}, {Title: "No id", Actions: actions, Body: `<p>x</p>`}} {
		done := ask(card)
		next := openCardTab(t, <-opened)
		next.event(cardEvent{Event: "closed", Rev: 1})
		if r := <-done; r.text != `{"status":"closed","display":"browser"}` {
			t.Fatalf("%q", r.text)
		}
	}
	tab.event(cardEvent{Event: "closed", Rev: 1})
	if r := <-again; r.text != `{"status":"closed","display":"browser"}` {
		t.Fatalf("%q", r.text)
	}
	if _, err := (cardRequest{ID: "no spaces", Title: "t", Body: "b"}).accept(); err == nil {
		t.Fatal("an id with a space was accepted")
	}
}

// The viewer is told to ask for the answers and then to load the next version; if its page does
// not report in time, the next version is loaded anyway.
func TestCardViewerIsToldToKeepAndLoad(t *testing.T) {
	cardSeams(t, "viewer")
	prev := cardKeepWait
	t.Cleanup(func() { cardKeepWait = prev })
	cardKeepWait = 80 * time.Millisecond
	for _, reports := range []bool{true, false} {
		var told []string
		w := &cardWindow{display: "viewer", events: make(chan cardEvent, 8), gone: make(chan struct{}), close: func() {}}
		w.snapshot = func() {
			told = append(told, "snapshot")
			if reports {
				w.events <- cardEvent{Event: "kept", Rev: 1, Answers: cardStrings{"who": "Sam"}}
			}
		}
		s := &cardSession{doc: cardFixture(t, cardRequest{Body: "<input name=who>"}), rev: 1, changed: make(chan struct{}, 1)}
		loaded := make(chan map[string]string, 1)
		w.load = func() error {
			_, kept, rev := s.current()
			told = append(told, fmt.Sprint("load ", rev))
			loaded <- kept
			return nil
		}
		prevWindow := cardWindowFor
		open := make(chan struct{})
		cardWindowFor = func(context.Context, *cardSession) (*cardWindow, error) { close(open); return w, nil }
		done := make(chan string, 1)
		go func() {
			text, _, _ := cardPanel(t.Context(), "%1", panelOwner{}, panelPresentation{Card: s})
			done <- text
		}()
		<-open
		if _, ok := s.replace(cardFixture(t, cardRequest{Body: "<input name=who><p>two</p>"}), nil); !ok {
			t.Fatal("an open card refused its replacement")
		}
		kept := <-loaded
		if reports != (kept["who"] == "Sam") {
			t.Errorf("reports=%v: loaded with %v", reports, kept)
		}
		w.events <- cardEvent{Event: "closed", Rev: 2}
		if text := <-done; text != `{"status":"closed","display":"viewer"}` {
			t.Errorf("ended with %q", text)
		}
		cardWindowFor = prevWindow
		if !slices.Equal(told, []string{"snapshot", "load 2"}) {
			t.Errorf("reports=%v: the viewer was told %v", reports, told)
		}
		if _, ok := s.replace(s.doc, nil); ok {
			t.Error("a closed card accepted a replacement")
		}
	}
}

// No window: Show writes the card to a file and says where; a card that asks goes to the terminal
// panel with its title, what its fields would have asked, and its actions.
func TestCardFallsBackWithoutAWindow(t *testing.T) {
	cardSeams(t, "none")
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	answer, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: &cardRequest{Title: "Migration plan", Body: `<p>Three steps.</p><script>one()</script>`}})
	if err != nil {
		t.Fatal(err)
	}
	var r cardResult
	if json.Unmarshal([]byte(answer), &r) != nil || r.Display != "file" || r.Status != "written" || r.Path == "" || !strings.Contains(r.Detail, "No window") || !strings.Contains(r.Detail, "scripts do not run") {
		t.Fatalf("result %q", answer)
	}
	home, _ := os.UserHomeDir()
	if !strings.HasPrefix(r.Path, home) {
		t.Fatalf("card written outside the scratch area: %s", r.Path)
	}
	page, err := os.ReadFile(r.Path)
	info, _ := os.Stat(r.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("card file: %v, %v", err, info)
	}
	data := cardHostDataIn(t, string(page))
	// The file opens in a browser, so it is sealed as the local page is: no card script in it.
	if data.Channel != "file" || data.Title != "Migration plan" || !strings.Contains(data.Document, "<p>Three steps.</p>") || !strings.Contains(data.Document, cardFramePolicy(nil)) || strings.Contains(data.Document, "one()") {
		t.Fatalf("the file is not the sealed card: %+v", data.Title)
	}
	if len(desk.slots) != 0 {
		t.Fatal("a slot was kept for a card that was written to a file")
	}

	// A card that asks: the terminal panel is given the title, the fields and the action labels.
	var shown panelPresentation
	pick := 1
	cardPresent = func(_ context.Context, pane string, p panelPresentation) (string, error) {
		shown = p
		return cardTerminalReply(p.Actions, pick)
	}
	card := &cardRequest{Title: "Which migration?", Actions: []cardAction{{ID: "go", Label: "Start", Default: true}, {ID: "wait", Label: "Not yet"}}, Body: `
		<fieldset><legend>Order</legend>
		<label><input type="radio" name="order" value="expand" data-card-recommended> Expand, then contract</label>
		<label><input type="radio" name="order" value="lock" data-card-current> Lock the table</label>
		<label><input type="radio" name="order" value="other" data-card-write-in> Something else</label></fieldset>
		<label for="n">Notes for the reviewer</label><textarea id="n" name="notes"></textarea>
		<label><input type="checkbox" name="backup" checked> Take a backup first</label>
		<select name="window"><option value="night">Tonight</option><option value="week" data-card-recommended>Weekend</option></select>
		<input type="hidden" name="variant" value="b"><input name="bare"><script>card.setAnswer('x', 'y')</script>`}
	answer, err = desk.askCard(t.Context(), panelQuestion{Kind: "card", Card: card})
	if err != nil {
		t.Fatal(err)
	}
	if shown.Question != "Which migration?" || !slices.Equal(shown.Options, []string{"Start", "Not yet"}) || shown.Card != nil || !shown.Show || shown.Review {
		t.Fatalf("terminal panel was given %+v", shown.panelQuestion)
	}
	for _, line := range []string{
		"cannot be filled in here",
		"  Order [order]: Expand, then contract (recommended) / Lock the table (current) / Something else (write-in)",
		"  Notes for the reviewer [notes] (text)",
		"  Take a backup first [backup] (yes or no)",
		"  window: Tonight / Weekend (recommended)",
		"  bare (text)",
	} {
		if !strings.Contains(shown.Body, line) {
			t.Errorf("terminal body lacks %q:\n%s", line, shown.Body)
		}
	}
	if strings.Contains(shown.Body, "variant") || strings.Contains(shown.Body, "setAnswer") {
		t.Errorf("terminal body shows what is not a field:\n%s", shown.Body)
	}
	if json.Unmarshal([]byte(answer), &r) != nil || r.Action != "wait" || r.Display != "terminal" || !strings.Contains(r.Detail, "terminal panel") || !strings.Contains(r.Detail, "order, notes, backup, window, bare") {
		t.Fatalf("terminal result %q", answer)
	}
	if !strings.Contains(answer, `"action":"wait","answers":{}`) {
		t.Fatalf("an answered card carries its answers, even none: %s", answer)
	}
	// What the popup process receives lists the labels and nothing of the card itself.
	wire, _ := json.Marshal(shown)
	if !strings.Contains(string(wire), `"Options":["Start","Not yet"]`) || strings.Contains(string(wire), "Actions") || strings.Contains(string(wire), `"go"`) {
		t.Fatalf("popup payload %s", wire)
	}
	// The popup lists the actions as numbered choices and answers with the one picked.
	model := newAskModel(shown.panelQuestion)
	model.body, model.custom = shown.Body, shown.Options
	var lines []string
	for _, l := range model.lines() {
		lines = append(lines, l.text)
	}
	if text := strings.Join(lines, "\n"); !strings.Contains(text, "› 1. Start") || !strings.Contains(text, "  2. Not yet") || !strings.Contains(text, "Which migration?") {
		t.Fatalf("popup shows:\n%s", text)
	}
	next, _ := model.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if next.(askModel).answer != 1 {
		t.Fatalf("pressing 2 answered %d", next.(askModel).answer)
	}
	// Dismissed, and an index the card does not have.
	pick = -1
	if answer, err = desk.askCard(t.Context(), panelQuestion{Kind: "card", Card: card}); err != nil || !strings.Contains(answer, `"status":"dismissed"`) || strings.Contains(answer, `"action"`) {
		t.Fatalf("dismissed: %q, %v", answer, err)
	}
	if _, err := cardTerminalReply(card.Actions, 2); err == nil {
		t.Fatal("an action the card does not have was accepted")
	}
}

// Actions and answers: the buttons are the host's, the press comes back as {action, answers}, and
// only an action the card offered, for the card as it now stands, is taken.
func TestCardAnswersRoundTrip(t *testing.T) {
	opened := cardSeams(t, "browser")
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	card := &cardRequest{Title: "Pricing page", Width: 900, Actions: []cardAction{{ID: "pick", Label: "Use this one", Default: true}, {ID: "neither", Label: "Neither", Danger: true}},
		Body: `<label><input type="radio" name="variant" value="a"> A</label><label><input type="radio" name="variant" value="b"> B</label><textarea name="notes"></textarea>`}
	type reply struct {
		text string
		err  error
	}
	done := make(chan reply, 1)
	go func() {
		text, err := desk.askCard(t.Context(), panelQuestion{Kind: "card", Question: "ignored when the card has a title", Card: card})
		done <- reply{text, err}
	}()
	tab := openCardTab(t, <-opened)
	data, _ := tab.page()
	if data.Title != "Pricing page" || data.Width != 900 || len(data.Actions) != 2 || data.Actions[0] != card.Actions[0] || data.Actions[1] != card.Actions[1] || data.Rev != 1 {
		t.Fatalf("host data %+v", data.Actions)
	}
	// The card's document carries no button of the host's and no action id.
	if strings.Contains(data.Document, "Use this one") || strings.Contains(data.Document, `"pick"`) {
		t.Fatal("the actions are inside the card")
	}
	waiting := func(what string) {
		t.Helper()
		select {
		case r := <-done:
			t.Fatalf("%s ended the call: %q, %v", what, r.text, r.err)
		case <-time.After(150 * time.Millisecond):
		}
	}
	if status := tab.event(cardEvent{Event: "ready", Rev: 1}); status != http.StatusNoContent {
		t.Fatalf("ready: %d", status)
	}
	waiting("ready")
	tab.event(cardEvent{Event: "result", Rev: 1, Action: "delete-everything", Answers: cardStrings{"variant": "a"}})
	waiting("an action the card does not offer")
	tab.event(cardEvent{Event: "result", Rev: 7, Action: "pick", Answers: cardStrings{"variant": "a"}})
	waiting("a press for another version of the card")
	if res, _ := tab.do(http.MethodPost, "/api/card/event", `{"event":"result","rev":1,"action":"pick","answers":{"variant":1}}`, true); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("an answer that is not a string: %d", res.StatusCode)
	}
	waiting("an answer that is not a string")
	tab.event(cardEvent{Event: "result", Rev: 1, Action: "pick", Answers: cardStrings{"variant": "b", "notes": "B reads better\non a phone"}})
	select {
	case r := <-done:
		if r.err != nil || r.text != `{"action":"pick","answers":{"notes":"B reads better\non a phone","variant":"b"},"display":"browser"}` {
			t.Fatalf("answer %q, %v", r.text, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the press did not come back")
	}

	// Closing the card answers the call without an action; show with actions waits the same way.
	go func() {
		text, err := desk.showCard(t.Context(), showRequest{Kind: "card", Card: card})
		done <- reply{text, err}
	}()
	tab = openCardTab(t, <-opened)
	tab.event(cardEvent{Event: "closed", Rev: 1})
	if r := <-done; r.err != nil || r.text != `{"status":"closed","display":"browser"}` {
		t.Fatalf("closed: %q, %v", r.text, r.err)
	}
	// A card that stopped answering: the action is still the person's, and the result says so.
	go func() {
		text, err := desk.askCard(t.Context(), panelQuestion{Kind: "card", Card: card})
		done <- reply{text, err}
	}()
	tab = openCardTab(t, <-opened)
	tab.event(cardEvent{Event: "result", Rev: 1, Action: "neither", Unresponsive: true})
	if r := <-done; r.err != nil || !strings.Contains(r.text, `"action":"neither","answers":{}`) || !strings.Contains(r.text, "did not answer") {
		t.Fatalf("unresponsive: %q, %v", r.text, r.err)
	}
	// A cancelled call takes its card down.
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		text, err := desk.askCard(ctx, panelQuestion{Kind: "card", Card: card})
		done <- reply{text, err}
	}()
	<-opened
	cancel()
	if r := <-done; r.err == nil {
		t.Fatalf("cancelled call returned %q", r.text)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(desk.slots) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("a cancelled card kept its slot")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// ask validates a card the way it validates its other kinds.
	for _, q := range []panelQuestion{
		{Kind: "card", Card: &cardRequest{Title: "t", Body: "b"}},
		{Kind: "card", Question: "q"},
		{Kind: "yesno", Question: "q", Card: card},
		{Kind: "card", Card: &cardRequest{Body: "b", Actions: card.Actions}},
	} {
		if q.validate() == nil {
			t.Errorf("ask accepted %+v", q)
		}
	}
	if err := (panelQuestion{Kind: "card", Card: card}).validate(); err != nil {
		t.Errorf("ask refused a card: %v", err)
	}
	if err := (panelQuestion{Kind: "card", Question: "From the question", Card: &cardRequest{Body: "b", Actions: card.Actions}}).validate(); err != nil {
		t.Errorf("ask refused a card titled by its question: %v", err)
	}
}

// With no card, show and ask are what they were.
func TestShowAndAskWithoutACardAreUnchanged(t *testing.T) {
	p, err := showRequest{Kind: "text", Text: "a\tb\r\n\x1b[31mc", Title: "T"}.prepare()
	if err != nil || p.Card != nil || p.Body != "a    b\n[31mc" || p.Kind != "text" || !p.Show || p.Review || p.File != "" {
		t.Fatalf("text preview changed: %+v, %v", p, err)
	}
	// What the popup is sent is byte for byte what it was sent before cards.
	b, _ := json.Marshal(p)
	if string(b) != `{"question":"T","kind":"text","Show":true,"Review":false,"Body":"a    b\n[31mc","File":""}` {
		t.Fatalf("presentation on the wire: %s", b)
	}
	if _, err := (showRequest{Kind: "diff", Text: "+a", WantsApproval: true}).prepare(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []showRequest{
		{Kind: "text", Text: "x", Card: &cardRequest{Title: "t", Body: "b"}},
		{Kind: "nope", Text: "x"},
		{Kind: "html"},
	} {
		if _, err := r.prepare(); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	for _, q := range []panelQuestion{{Kind: "yesno", Question: "Go?"}, {Kind: "choices", Question: "Which?", Choices: []string{"a", "b"}}} {
		if err := q.validate(); err != nil {
			t.Fatal(err)
		}
	}
	if got := (panelQuestion{Kind: "choices", Choices: []string{"a", "b"}}).options(); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatal(got)
	}
	// A card needs kind card, and kind card needs a card.
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	if _, err := desk.showCard(t.Context(), showRequest{Kind: "card"}); err == nil {
		t.Error("kind card without a card was accepted")
	}
	if _, err := desk.showCard(t.Context(), showRequest{Kind: "card", Text: "x", Card: &cardRequest{Title: "t", Body: "b"}}); err == nil {
		t.Error("a card with text was accepted")
	}
}
