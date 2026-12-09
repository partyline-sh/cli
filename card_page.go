package main

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

// The page a card is shown in. One renderer for the macOS viewer and the local page server: a
// trusted host page Partyline wrote (localpage/card/host.html, host.js, validate.js, host.css)
// and, inside it, the card in a sandboxed frame loaded with srcdoc.
//
// THE SEAL (docs/plans/cards.md). The card is untrusted: the agent that wrote it may have read
// hostile content. Do not loosen any of this to make a card work.
//
//   - The frame is <iframe sandbox="allow-scripts"> WITHOUT allow-same-origin, loaded with srcdoc.
//   - The card document's policy is exactly cardFramePolicy: default-src 'none'; img-src data:;
//     style-src 'unsafe-inline'; script-src with the SHA-256 of each inline script present when the
//     card arrived (and of our bridge), and nothing else. So no network of any kind, no script by
//     address, no script injected later, no inline event-handler attributes.
//   - <meta http-equiv=refresh>, <base> and <link> are stripped (card_html.go); the host refuses
//     every navigation of the frame (its own policy has no frame-src, and the viewer's navigation
//     policy allows about:srcdoc only).
//   - The only channel is postMessage, and the host validates every message (validate.js). A card
//     can never trigger an action: only a press on a host-drawn button sends.
//   - Images are data: URIs only.
//   - In a browser (the local page server, or a card written to a file) the card's own scripts do
//     not run: they are left out of the framed document and its policy names the bridge alone.
//   - Nothing else in the HTML is sanitised. The sandbox and the policy are the boundary.
//
// Why a browser runs no card script. The policy is the whole network boundary there, and it has
// gaps a card's script can reach: Chrome does not implement the webrtc directive, so a frame the
// card makes for itself (an <iframe srcdoc> running a script whose hash the policy names) has
// WebRTC and sends STUN and TURN packets to an address of its choosing; and <link rel=prerender>
// sends a request whatever default-src says (both found in review, 2026-12). The macOS viewer
// blocks every request with a content rule list and turns WebRTC off, so scripts run there and
// nowhere else. Where that cannot be guaranteed the capability is removed, not the guarantee.
//
// One thing the plan does not say and the host page's own policy carries. A srcdoc frame inherits
// its parent's policy, so in the viewer the host page has to permit the card's inline scripts too.
// It names them by SHA-384, never SHA-256: a browser lets a script be loaded BY ADDRESS when its
// integrity attribute matches a hash in script-src, which under the card's policy alone lets a
// card script send a request to any address. With the two policies naming the scripts by
// different algorithms no integrity value satisfies both, and the request is refused.
//
// The host policy also carries webrtc 'block', which the frame inherits the same way. Browsers
// that do not know the directive ignore it, Chrome among them, so it protects nothing there: what
// protects the browser path is that no card script runs on it.

func cardHash(algorithm, text string) string {
	var sum []byte
	switch algorithm {
	case "sha256":
		s := sha256.Sum256([]byte(text))
		sum = s[:]
	case "sha384":
		s := sha512.Sum384([]byte(text))
		sum = s[:]
	default:
		panic("card: unknown hash " + algorithm)
	}
	return "'" + algorithm + "-" + base64.StdEncoding.EncodeToString(sum) + "'"
}

func cardHashes(algorithm string, scripts []string) string {
	var out []string
	seen := map[string]bool{}
	for _, s := range scripts {
		if h := cardHash(algorithm, s); !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return strings.Join(out, " ")
}

func cardFile(name string) string {
	b, err := localPageFiles.ReadFile("localpage/card/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// cardBridge is our script inside the frame: card.setAnswer, answering the host's request for
// answers, the size report and the write-in reveal. It is the card's only capability.
func cardBridge() string { return cardFile("bridge.js") }

// cardFramePolicy is the card document's Content-Security-Policy. Its shape is fixed by the plan.
func cardFramePolicy(scripts []string) string {
	return "default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src " +
		cardHashes("sha256", append([]string{cardBridge()}, scripts...))
}

// cardRunsScripts says whether a card's own scripts run where this channel shows it: in the
// macOS viewer only. The local page server ("served") and a card written to a file ("file") are
// opened in a browser.
func cardRunsScripts(channel string) bool { return channel == "viewer" }

// cardFrameDocument is the srcdoc: the policy first, then the neutral stylesheet and the bridge,
// then the body. Where the card's scripts do not run, they are not in it and the policy names the
// bridge alone.
func cardFrameDocument(d *cardDoc, channel string) string {
	body, scripts := d.Plain, []string(nil)
	if cardRunsScripts(channel) {
		body, scripts = d.Body, d.Scripts
	}
	return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="` +
		cardFramePolicy(scripts) + `"><style>` + cardFile("card.css") + `</style><script>` + cardBridge() +
		`</script></head><body>` + body + `</body></html>`
}

func cardHostScript() string { return cardFile("validate.js") + "\n" + cardFile("host.js") }

// cardHostPolicy is the host page's policy. On the local page server ("served") the page talks
// to its own origin; in the viewer it talks to the window and to nothing else. It names the card's
// scripts only where they run.
func cardHostPolicy(d *cardDoc, channel string) string {
	scripts := []string{cardHostScript(), cardBridge()}
	if cardRunsScripts(channel) {
		scripts = append(scripts, d.Scripts...)
	}
	// webrtc 'block' is kept for the browsers that know it; Chrome does not, and the protection
	// on the browser path is that no card script runs there (see above).
	p := "default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src " +
		cardHashes("sha384", scripts) + "; base-uri 'none'; form-action 'none'; webrtc 'block'"
	if channel == "served" {
		p += "; connect-src 'self'; frame-ancestors 'none'"
	}
	return p
}

type cardHostData struct {
	Title    string            `json:"title"`
	Width    int               `json:"width"`
	Actions  []cardAction      `json:"actions"`
	Document string            `json:"document"`
	Kept     map[string]string `json:"kept"`
	Rev      int               `json:"rev"`
	Channel  string            `json:"channel"` // viewer, served or file
}

// cardHostDocument is the whole page as one document: nothing in it is loaded by address.
func cardHostDocument(d *cardDoc, kept map[string]string, rev int, channel string) string {
	if kept == nil {
		kept = map[string]string{}
	}
	actions := d.Actions
	if actions == nil {
		actions = []cardAction{}
	}
	// encoding/json writes <, > and & as \u escapes, so the data cannot end its own script element.
	data, _ := json.Marshal(cardHostData{d.Title, d.Width, actions, cardFrameDocument(d, channel), kept, rev, channel})
	parts := map[string]string{
		"{{POLICY}}": cardHostPolicy(d, channel),
		"{{STYLE}}":  cardFile("host.css"),
		"{{DATA}}":   string(data),
		"{{SCRIPT}}": cardHostScript(),
	}
	// One pass over the template only: a card whose text contains a placeholder changes nothing.
	return cardSlot.ReplaceAllStringFunc(cardFile("host.html"), func(name string) string { return parts[name] })
}

var cardSlot = regexp.MustCompile(`\{\{(POLICY|STYLE|DATA|SCRIPT)\}\}`)
