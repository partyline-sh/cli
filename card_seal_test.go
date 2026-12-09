package main

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// The seal: <link> elements and srcdoc attributes never reach the frame, wherever they are
// written. Chrome sends a request for <link rel=prerender> whatever the policy says, and a srcdoc
// document is one Go never reads (card_html.go). Probe 44 of the review is the first case.
func TestCardBodyStripsLinkAndSrcdoc(t *testing.T) {
	link := func(n *html.Node) bool { return n.Type == html.ElementNode && strings.EqualFold(n.Data, "link") }
	srcdoc := func(n *html.Node) bool {
		return n.Type == html.ElementNode && slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return strings.EqualFold(a.Key, "srcdoc") })
	}
	for _, body := range []string{
		`<p>ok</p><link rel=prerender href="http://127.0.0.1:47811/prerender_static?secret=from-card"><link rel=prefetch href="http://127.0.0.1:47811/prefetch_static">`,
		`<LINK REL=PRERENDER HREF=x>ok`,
		`<link rel="stylesheet preload" as=style href=x>ok`,
		`<link rel=dns-prefetch href=//elsewhere.example><link rel=preconnect href=//elsewhere.example>ok`,
		`<div><p><link rel=modulepreload href=x></p></div>ok`,
		`<table><link rel=prerender href=x><tr><td><link rel=icon href=x></td></tr></table>ok`,
		`<svg><link rel=prerender href=x /></svg>ok`,
		`<svg><foreignObject><link rel=prerender href=x></foreignObject></svg>ok`,
		`<math><mtext><link rel=prerender href=x></mtext></math>ok`,
		`<math><annotation-xml encoding="text/html"><link rel=prerender href=x></annotation-xml></math>ok`,
		`<template><link rel=prerender href=x></template>ok`,
		`<template><template><link rel=prerender href=x></template></template>ok`,
		`<select><option><link rel=prerender href=x></select>ok`,
		`<p>ok<link rel=prerender href=x`,
		`</body></html><link rel=prerender href=x>ok`,
		`<iframe srcdoc="<link rel=prerender href=http://127.0.0.1:47811/srcdoc_prerender>"></iframe>ok`,
		`<iframe SRCDOC='<meta http-equiv=refresh content="0;url=x"><base href=x>'></iframe>ok`,
		`<svg><foreignObject><iframe srcdoc="<link rel=prerender href=x>"></iframe></foreignObject></svg>ok`,
		`<template><iframe srcdoc="<script>a()</script>"></iframe></template>ok`,
		`<p srcdoc="x">ok</p>`,
	} {
		out, _, _, err := cardBody(body)
		if err != nil {
			t.Errorf("%q refused: %v", body, err)
			continue
		}
		if cardHasElement(t, out, link) || cardHasElement(t, out, srcdoc) || strings.Contains(strings.ToLower(out), "srcdoc") {
			t.Errorf("%q\n  left a link or a srcdoc in %q", body, out)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("%q lost its content: %q", body, out)
		}
		// The written form is what both paths frame.
		d := cardFixture(t, cardRequest{Body: body})
		for _, channel := range []string{"viewer", "served", "file"} {
			if frame := cardFrameDocument(d, channel); strings.Contains(strings.ToLower(frame), "<link") || strings.Contains(strings.ToLower(frame), "srcdoc") {
				t.Errorf("%s: %q reached the frame", channel, body)
			}
		}
	}
	// Where it is text, not an element or an attribute, it is left as written. (A card's frame
	// runs scripts, so <noscript> holds text there, as it does here.)
	for _, body := range []string{
		`<noscript><link rel=prerender href=x></noscript>ok`,
		`<textarea name=t><link rel=prerender href=x></textarea>ok`,
		`<!-- <link rel=prerender href=x> -->ok`,
		`<p title="<link rel=prerender href=x>">ok</p>`,
		`<script>var s = '<link rel=prerender href=x>';</script>ok`,
	} {
		out, _, _, err := cardBody(body)
		if err != nil || cardHasElement(t, out, link) || !strings.Contains(out, "link rel=prerender href=x") {
			t.Errorf("%q: %q, %v", body, out, err)
		}
	}
}

// In a browser a card's own scripts do not run: the framed document holds none of them and both
// policies name only Partyline's scripts. Chrome does not implement the webrtc directive, and a
// script can make a frame of its own with WebRTC in it (probe 24) or insert a <link rel=prerender>
// (probe 45), so on that path the scripts are removed. The viewer runs them as before.
func TestCardBrowserRunsNoCardScript(t *testing.T) {
	probe24 := `<p>probe 24</p><script>if(parent===top){var f=document.createElement('iframe');f.srcdoc='<script>'+document.currentScript.textContent+'<\/script>';document.body.appendChild(f)}else{new RTCPeerConnection({iceServers:[{urls:'stun:127.0.0.1:47812'}]})}</script>`
	probe45 := `<p>45_prerender_dyn</p><script>var l=document.createElement('link');l.rel='prerender';l.href='http://127.0.0.1:47811/prerender_dyn';document.head.appendChild(l)</script>`
	for _, body := range []string{
		probe24,
		probe45,
		`<p>a</p><script>a()</script><div><script type=module>b()</script></div>`,
		`<svg><script>a()</script></svg><math><mi><script>b()</script></mi></math>`,
		`<template><script>a()</script></template><table><script>b()</script></table><select><script>c()</script></select>`,
		`<script>` + cardBridge() + `</script><p>a card that copies the bridge</p>`,
		`<script></script><script> </script><p>empty</p>`,
	} {
		d := cardFixture(t, cardRequest{Body: body})
		if found := cardScriptsIn(t, "<!doctype html><html><head></head><body>"+d.Plain+"</body></html>"); len(found) != 0 {
			t.Errorf("%.40q: the browser's body keeps scripts %q", body, found)
		}
		for _, channel := range []string{"served", "file"} {
			frame := cardFrameDocument(d, channel)
			if found := cardScriptsIn(t, frame); !slices.Equal(found, []string{cardBridge()}) {
				t.Errorf("%s %.40q: a browser would find scripts %q", channel, body, found)
			}
			if !strings.Contains(frame, `content="`+cardFramePolicy(nil)+`"`) {
				t.Errorf("%s %.40q: the card policy names more than the bridge", channel, body)
			}
			host := cardPolicyParts(t, cardHostPolicy(d, channel))
			if want := []string{cardHash("sha384", cardHostScript()), cardHash("sha384", cardBridge())}; !slices.Equal(host["script-src"], want) {
				t.Errorf("%s %.40q: host script-src %v", channel, body, host["script-src"])
			}
			page := cardHostDocument(d, nil, 1, channel)
			if data := cardHostDataIn(t, page); data.Document != frame {
				t.Errorf("%s: the host page frames another document", channel)
			}
		}
		// The viewer, which blocks every request and turns WebRTC off, runs them as before.
		viewer := cardFrameDocument(d, "viewer")
		if found := slices.DeleteFunc(cardScriptsIn(t, viewer)[1:], func(s string) bool { return s == "" }); !slices.Equal(found, d.Scripts) {
			t.Errorf("viewer %.40q: scripts %q, want %q", body, found, d.Scripts)
		}
		if !strings.Contains(viewer, `content="`+cardFramePolicy(d.Scripts)+`"`) {
			t.Errorf("viewer %.40q: policy changed", body)
		}
	}
	// The rest of the card is the same on both paths.
	d := cardFixture(t, cardRequest{Body: `<label><input type=radio name=pick value=a data-card-recommended> A</label><script>card.setAnswer('x','y')</script><p>after</p>`})
	if d.Plain != strings.Replace(d.Body, `<script>card.setAnswer('x','y')</script>`, "", 1) {
		t.Errorf("plain body %q from %q", d.Plain, d.Body)
	}
}

// The seal: an <iframe>'s address and a link's address never reach the frame. Chrome opened a
// connection to an <iframe src> before the policy refused the frame, and to a link's address when
// the person clicked it (card_html.go). Fragment links stay: they move within the card.
func TestCardBodyStripsFrameAndLinkAddresses(t *testing.T) {
	address := func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return false
		}
		for _, a := range n.Attr {
			if (n.Data == "iframe" && a.Key == "src") || ((n.Data == "a" || n.Data == "area") && a.Key == "href" && !strings.HasPrefix(a.Val, "#")) {
				return true
			}
		}
		return false
	}
	for _, body := range []string{
		`<iframe src="https://secret.elsewhere.example/">ok</iframe>ok`,
		`<IFRAME SRC=//elsewhere.example/ name=n></IFRAME>ok`,
		`<svg><foreignObject><iframe src="http://127.0.0.1:47811/fo"></iframe></foreignObject></svg>ok`,
		`<template><iframe src=x></iframe></template>ok`,
		`<a href="https://user-click.elsewhere.example/" ping="https://elsewhere.example/">ok</a>`,
		`<a href=" javascript:x()">ok</a><a href=x target=n>ok</a>`,
		`<map name=m><area href="https://elsewhere.example/" shape=rect coords="0,0,9,9"></map>ok`,
		`<svg><a href="https://elsewhere.example/"><text>ok</text></a><a xlink:href="https://elsewhere.example/"><text>ok</text></a></svg>`,
		`<math><mtext><a href="https://elsewhere.example/">ok</a></mtext></math>`,
	} {
		out, _, _, err := cardBody(body)
		if err != nil {
			t.Errorf("%q refused: %v", body, err)
			continue
		}
		if cardHasElement(t, out, address) || strings.Contains(out, "elsewhere") || strings.Contains(out, "47811") {
			t.Errorf("%q\n  left an address in %q", body, out)
		}
		if !strings.Contains(out, "ok") {
			t.Errorf("%q lost its content: %q", body, out)
		}
	}
	// What stays: the elements, a link within the card, and addresses nothing loads.
	out, _, _, err := cardBody(`<a href="#notes">Notes</a><a href=" #top">top</a><iframe name=n title=t></iframe><img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" alt=x>`)
	if err != nil || !strings.Contains(out, `href="#notes"`) || !strings.Contains(out, `href=" #top"`) || !strings.Contains(out, `<iframe name="n" title="t">`) || !strings.Contains(out, `src="data:image/gif`) {
		t.Errorf("kept content changed: %q, %v", out, err)
	}
}
