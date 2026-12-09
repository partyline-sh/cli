package main

import (
	"os"
	"strings"
	"testing"
)

// The macOS viewer is Swift and is not run by these tests (it opens windows). What the seal
// depends on in it is held here as text, so a change that drops a guard fails a check.
func TestViewerKeepsItsGuards(t *testing.T) {
	b, err := os.ReadFile("cmd/ptln-show/main.swift")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	part := func(from, to string) string {
		t.Helper()
		i, j := strings.Index(src, from), strings.Index(src, to)
		if i < 0 || j < i {
			t.Fatalf("main.swift no longer has %q before %q", from, to)
		}
		return src[i:j]
	}
	file := part("final class Reviewer", "// Screenshots:")
	card := part("final class CardViewer", "func cardMain(")
	app := part("func loopback(", "func appMain(")

	// File, image and HTML previews: JavaScript off, every request blocked, one address allowed.
	for _, kept := range []string{
		"configuration.defaultWebpagePreferences.allowsContentJavaScript = false",
		`{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}}`,
		"action.targetFrame?.isMainFrame == true && action.request.url == file ? .allow : .cancel",
	} {
		if !strings.Contains(file, kept) {
			t.Errorf("file previews lost %q", kept)
		}
	}
	if strings.Contains(file, "userContentController.add(self") || strings.Contains(file, "evaluateJavaScript") {
		t.Error("file previews gained a script channel")
	}
	if strings.Count(src, "allowsContentJavaScript = true") != 1 || !strings.Contains(card, "allowsContentJavaScript = true") {
		t.Error("JavaScript is on somewhere other than the card's host page")
	}

	// Card windows: every request still blocked, nothing but the host file and about:srcdoc loads,
	// only the main frame is heard, only known events leave, WebRTC is off.
	for _, kept := range []string{
		`[{"trigger":{"url-filter":"^https?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^wss?:"},"action":{"type":"block"}},{"trigger":{"url-filter":"^ftp:"},"action":{"type":"block"}}]`,
		"guard let frame = action.targetFrame, let url = action.request.url else { decisionHandler(.cancel); return }",
		"decisionHandler(url == file ? .allow : .cancel)",
		`decisionHandler(url.absoluteString == "about:srcdoc" ? .allow : .cancel)`,
		"guard message.frameInfo.isMainFrame,",
		`guard ["ready", "result", "closed", "kept"].contains(event) else { return }`,
		`NSSelectorFromString("_setPeerConnectionEnabled:")`,
		"injectionTime: .atDocumentStart, forMainFrameOnly: false",
		"web.loadFileURL(self.file, allowingReadAccessTo: self.file)",
	} {
		if !strings.Contains(card, kept) {
			t.Errorf("card windows lost %q", kept)
		}
	}
	if strings.Contains(card, "ignore-previous-rules") || strings.Contains(card, "createWebViewWith") {
		t.Error("card windows let a request or a new window through")
	}
	// The press that stands in for the person exists only where no window is shown.
	if !strings.Contains(src, `press: offscreen ? options["--press"] : nil`) || !strings.Contains(src, `probes: offscreen && flags.contains("--probe")`) {
		t.Error("the viewer can press a card's action in a window the person sees")
	}

	// App windows: loopback only, by navigation policy and by rule list, and the address is checked again.
	for _, kept := range []string{
		`host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"`,
		"parts.user == nil, parts.password == nil",
		`(:[0-9]+)?/"},"action":{"type":"ignore-previous-rules"}}`,
		"decisionHandler(loopback(url) || blank ? .allow : .cancel)",
		"windowFeatures: WKWindowFeatures) -> WKWebView? { nil }",
	} {
		if !strings.Contains(app, kept) {
			t.Errorf("app windows lost %q", kept)
		}
	}
	if !strings.Contains(src, `guard let address = URL(string: positional[0]), loopback(address), address.scheme?.lowercased() == "http",`) {
		t.Error("the viewer no longer checks the app's address itself")
	}
	if strings.Contains(app, `"partyline"`) || strings.Contains(app, "WKScriptMessageHandler") {
		t.Error("app windows gained a bridge")
	}
}
