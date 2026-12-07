package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// show kind app opens the person's own app on this machine and nothing else.
func TestShowAppAcceptsLoopbackOnly(t *testing.T) {
	for raw, want := range map[string]string{
		"http://127.0.0.1:3000":                  "http://127.0.0.1:3000",
		"http://127.0.0.1:3000/":                 "http://127.0.0.1:3000/",
		"http://localhost:5173/pricing?plan=pro": "http://localhost:5173/pricing?plan=pro",
		"http://[::1]:8080/a/b#top":              "http://[::1]:8080/a/b#top",
		"http://localhost:65535/":                "http://localhost:65535/",
		"http://127.0.0.1:1/@elsewhere.example":  "http://127.0.0.1:1/@elsewhere.example",
	} {
		if got, err := showAppURL(raw); err != nil || got != want {
			t.Errorf("%s: %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"",
		"127.0.0.1:3000",
		"//127.0.0.1:3000/",
		"https://127.0.0.1:3000/",
		"HTTP://127.0.0.1:3000/",
		"ws://127.0.0.1:3000/",
		"file:///etc/hosts",
		"javascript:alert(1)",
		"data:text/html,x",
		"http:127.0.0.1:3000",
		"http:/127.0.0.1:3000",
		"http://127.0.0.1/",
		"http://localhost/",
		"http://[::1]/",
		"http://127.0.0.1:/",
		"http://127.0.0.1:0/",
		"http://127.0.0.1:65536/",
		"http://127.0.0.1:080/",
		"http://127.0.0.1:80a/",
		"http://user@127.0.0.1:3000/",
		"http://user:pass@127.0.0.1:3000/",
		"http://@127.0.0.1:3000/",
		"http://127.0.0.1:3000@elsewhere.example/",
		"http://127.0.0.1:3000@elsewhere.example:80/",
		"http://localhost:3000@elsewhere.example/",
		"http://elsewhere.example:3000/",
		"http://elsewhere.example:3000/?http://127.0.0.1:3000/",
		"http://127.0.0.1.elsewhere.example:3000/",
		"http://localhost.elsewhere.example:3000/",
		"http://localhost.:3000/",
		"http://LOCALHOST:3000/",
		"http://127.1:3000/",
		"http://127.0.0.2:3000/",
		"http://0.0.0.0:3000/",
		"http://0x7f.0.0.1:3000/",
		"http://2130706433:3000/",
		"http://192.168.1.10:3000/",
		"http://[::]:3000/",
		"http://[::ffff:127.0.0.1]:3000/",
		"http://[0:0:0:0:0:0:0:1]:3000/",
		"http://::1:3000/",
		"http://127.0.0.1:3000\\@elsewhere.example/",
		"http://127.0.0.1:3000 /",
		" http://127.0.0.1:3000/",
		"http://127.0.0.1:3000/\n",
		"http://127.0.0.1:3000/\x00",
		"http://127.0.0.1:3000/é",
		"http://127.0.0.1%2f:3000/",
		"http://127.0.0.1:3000%40elsewhere.example/",
		"http://127.0.0.1:3000/" + strings.Repeat("a", 2048),
	} {
		if got, err := showAppURL(raw); err == nil {
			t.Errorf("%q was accepted as %q", raw, got)
		} else if !strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%q: the refusal does not say what is accepted: %v", raw, err)
		}
	}

	// With the viewer the app is queued for its own window, with the checked address.
	opened := cardSeams(t, "viewer")
	shown := make(chan panelPresentation, 1)
	cardPresent = func(_ context.Context, _ string, p panelPresentation) (string, error) {
		shown <- p
		return cardResult{Status: "closed", Display: "viewer"}.text(), nil
	}
	desk := newCardDesk(t.Context(), "%1", make(chan struct{}, 8))
	answer, err := desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://localhost:5173/pricing", Title: "Pricing page"})
	if err != nil || answer != `{"status":"queued","display":"viewer"}` {
		t.Fatalf("app in the viewer: %q, %v", answer, err)
	}
	select {
	case p := <-shown:
		if p.App != "http://localhost:5173/pricing" || p.Question != "Pricing page" || p.Card != nil || p.File != "" {
			t.Fatalf("presented %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app was not presented")
	}
	// Without the viewer the same check runs and the address opens in the default browser, which
	// confines nothing, and the result says so.
	cardDisplay = func() string { return "browser" }
	if answer, err = desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://127.0.0.1:3000/"}); err != nil || !strings.Contains(answer, `"status":"opened","display":"browser"`) || !strings.Contains(answer, "does not confine it") {
		t.Fatalf("app in the browser: %q, %v", answer, err)
	}
	if address := <-opened; address != "http://127.0.0.1:3000/" {
		t.Fatalf("the browser was given %q", address)
	}
	// No window: nothing opens, and the result says so.
	cardDisplay = func() string { return "none" }
	if answer, err = desk.showApp(t.Context(), showRequest{Kind: "app", URL: "http://127.0.0.1:3000/"}); err != nil || !strings.Contains(answer, `"display":"none"`) || !strings.Contains(answer, "http://127.0.0.1:3000/") {
		t.Fatalf("app with no window: %q, %v", answer, err)
	}
	// A refused address opens nothing, anywhere.
	for _, display := range []string{"viewer", "browser", "none"} {
		cardDisplay = func() string { return display }
		for _, r := range []showRequest{
			{Kind: "app", URL: "http://elsewhere.example:3000/"},
			{Kind: "app", URL: "https://127.0.0.1:3000/"},
			{Kind: "app"},
			{Kind: "app", URL: "http://127.0.0.1:3000/", Text: "x"},
			{Kind: "app", URL: "http://127.0.0.1:3000/", WantsApproval: true},
			{Kind: "app", URL: "http://127.0.0.1:3000/", Card: &cardRequest{Title: "t", Body: "b"}},
		} {
			if answer, err := desk.showApp(t.Context(), r); err == nil {
				t.Errorf("%s: %+v was shown: %s", display, r.URL, answer)
			}
		}
	}
	select {
	case address := <-opened:
		t.Fatalf("a refused address was opened: %s", address)
	case p := <-shown:
		t.Fatalf("a refused address was presented: %s", p.App)
	case <-time.After(100 * time.Millisecond):
	}
	// The other kinds do not take a url, and a card does not either.
	if _, err := (showRequest{Kind: "text", Text: "x", URL: "http://127.0.0.1:3000/"}).prepare(); err == nil {
		t.Error("a text preview accepted a url")
	}
	if _, err := desk.showCard(t.Context(), showRequest{Kind: "card", URL: "http://127.0.0.1:3000/", Card: &cardRequest{Title: "t", Body: "b"}}); err == nil {
		t.Error("a card accepted a url")
	}
}
