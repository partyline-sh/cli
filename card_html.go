package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The card body is parsed the way a browser parses it inside <body>, three elements are removed
// (<meta http-equiv=refresh>, <base> and <link>) and some addresses (srcdoc, an iframe's src, a
// link's ping and its href unless it is a #fragment), the inline scripts are read so each can be
// named by hash in the card's policy, and the tree is written out again. What is framed is that
// written form, never the text the agent sent, so the scripts Go hashed are the scripts the
// browser finds.
// A second form, with every script removed, is what a browser is given (card_page.go).
// Nothing else is removed: the frame's sandbox and policy are the boundary (card_page.go).
//
// <link> is removed because Chrome sends a request for <link rel=prerender> whatever the policy
// says (found in review, 2026-12). No card needs a link element: it has no stylesheet, icon or
// font by address to point one at. srcdoc is removed because the document it holds is one Go never
// reads: a frame written as <iframe srcdoc="<link rel=prerender ...>"> would carry the elements
// above past the strip, and in Chrome its prerender request was sent. An <iframe src> is removed
// because Chrome opened a connection to its address (a TLS hello, name and all, for https) before
// the frame's policy refused it, with no script and no click; and a link's address because a
// person's click on one did the same. Neither could ever load in a card.

type cardField struct {
	Name    string
	Label   string
	Kind    string   // text, choice or toggle
	Options []string // a choice's options, marked the way the card marked them
}

const cardDepthLimit = 256

var errCardUnstable = errors.New("card body does not read the same way twice once parsed, so it is refused rather than guessed at; simplify the markup (unclosed raw-text elements, tags inside svg or math, stray comment ends)")

func cardParse(src string) ([]*html.Node, error) {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	return html.ParseFragment(strings.NewReader(src), body)
}

func cardRender(nodes []*html.Node) (string, error) {
	var b strings.Builder
	for _, n := range nodes {
		if err := html.Render(&b, n); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func cardAttr(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val, true
		}
	}
	return "", false
}

// cardStripped reports whether the seal removes this element.
func cardStripped(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	if strings.EqualFold(n.Data, "base") || strings.EqualFold(n.Data, "link") {
		return true
	}
	if strings.EqualFold(n.Data, "meta") {
		v, _ := cardAttr(n, "http-equiv")
		return strings.EqualFold(strings.TrimSpace(v), "refresh")
	}
	return false
}

// cardStrippedAttr reports whether the seal removes this attribute of element n. In SVG an
// xlink:href is read as href in the xlink namespace, so the key alone is compared.
func cardStrippedAttr(n *html.Node, a html.Attribute) bool {
	switch {
	case strings.EqualFold(a.Key, "srcdoc"):
		return true
	case strings.EqualFold(n.Data, "iframe"):
		return strings.EqualFold(a.Key, "src")
	case strings.EqualFold(n.Data, "a") || strings.EqualFold(n.Data, "area"):
		return strings.EqualFold(a.Key, "ping") || (strings.EqualFold(a.Key, "href") && !strings.HasPrefix(strings.TrimSpace(a.Val), "#"))
	}
	return false
}

// cardWalk visits every node, removing the stripped elements and attributes when strip is set. It
// reports the scripts found and whether anything stripped was seen.
func cardWalk(nodes []*html.Node, strip bool) (kept []*html.Node, scripts []string, stripped bool, err error) {
	var visit func(n *html.Node, depth int) error
	visit = func(n *html.Node, depth int) error {
		if depth > cardDepthLimit {
			return fmt.Errorf("card body nests deeper than %d elements", cardDepthLimit)
		}
		strippedAttr := func(a html.Attribute) bool { return cardStrippedAttr(n, a) }
		if n.Type == html.ElementNode && slices.ContainsFunc(n.Attr, strippedAttr) {
			stripped = true
			if strip {
				n.Attr = slices.DeleteFunc(n.Attr, strippedAttr)
			}
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "script") {
			for _, name := range []string{"src", "href", "xlink:href"} {
				if _, ok := cardAttr(n, name); ok {
					return errors.New("a card's scripts are inline: a script loaded by address never runs in a card, so remove its " + name)
				}
			}
			var text strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					text.WriteString(c.Data)
				}
			}
			if text.Len() > 0 {
				scripts = append(scripts, text.String())
			}
		}
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if cardStripped(c) {
				stripped = true
				if strip {
					n.RemoveChild(c)
				}
			} else if err := visit(c, depth+1); err != nil {
				return err
			}
			c = next
		}
		return nil
	}
	for _, n := range nodes {
		if cardStripped(n) {
			stripped = true
			if strip {
				continue
			}
		} else if err = visit(n, 1); err != nil {
			return nil, nil, false, err
		}
		kept = append(kept, n)
	}
	return kept, scripts, stripped, nil
}

func cardIsScript(n *html.Node) bool {
	return n.Type == html.ElementNode && strings.EqualFold(n.Data, "script")
}

// cardScriptless removes every script element, in any namespace, from the tree, and reports how
// many it removed.
func cardScriptless(nodes []*html.Node) ([]*html.Node, int) {
	removed := 0
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if cardIsScript(c) {
				n.RemoveChild(c)
				removed++
			} else {
				visit(c)
			}
			c = next
		}
	}
	var kept []*html.Node
	for _, n := range nodes {
		if cardIsScript(n) {
			removed++
			continue
		}
		visit(n)
		kept = append(kept, n)
	}
	return kept, removed
}

// cardPlain is the written body with its scripts removed, held to the same fixed point: read
// again it has no script, nothing to strip, and writes out the same.
func cardPlain(out string) (string, error) {
	nodes, err := cardParse(out)
	if err != nil {
		return "", errCardUnstable
	}
	nodes, _ = cardScriptless(nodes)
	plain, err := cardRender(nodes)
	if err != nil {
		return "", errCardUnstable
	}
	again, err := cardParse(plain)
	if err != nil {
		return "", errCardUnstable
	}
	again, _, stripped, err := cardWalk(again, false)
	if err != nil || stripped {
		return "", errCardUnstable
	}
	if out2, err := cardRender(again); err != nil || out2 != plain {
		return "", errCardUnstable
	}
	if _, n := cardScriptless(again); n != 0 {
		return "", errCardUnstable
	}
	return plain, nil
}

// cardBody returns the body to frame, the text of each inline script in it, and its named form
// controls. A body it cannot read with certainty is refused.
func cardBody(src string) (string, []string, []cardField, error) {
	if !utf8.ValidString(src) || strings.ContainsRune(src, 0) {
		return "", nil, nil, errors.New("card body must be UTF-8 text without NUL characters")
	}
	// A browser reads CRLF and CR as LF before it parses; do the same before anything is hashed.
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	nodes, err := cardParse(src)
	if err != nil {
		return "", nil, nil, fmt.Errorf("card body is not readable HTML: %w", err)
	}
	nodes, scripts, _, err := cardWalk(nodes, true)
	if err != nil {
		return "", nil, nil, err
	}
	out, err := cardRender(nodes)
	if err != nil {
		return "", nil, nil, fmt.Errorf("card body cannot be written back as HTML: %w", err)
	}
	// Read the written form again. It must be a fixed point: the same scripts with the same text,
	// nothing left to strip, and the same bytes when written a second time.
	again, err := cardParse(out)
	if err != nil {
		return "", nil, nil, errCardUnstable
	}
	again, scripts2, stripped, err := cardWalk(again, false)
	if err != nil || stripped || !slices.Equal(scripts, scripts2) {
		return "", nil, nil, errCardUnstable
	}
	if out2, err := cardRender(again); err != nil || out2 != out {
		return "", nil, nil, errCardUnstable
	}
	distinct := map[string]bool{}
	for _, s := range scripts {
		distinct[s] = true
	}
	if len(distinct) > cardScriptLimit {
		return "", nil, nil, fmt.Errorf("a card takes at most %d inline scripts", cardScriptLimit)
	}
	if len(out) > 2*cardBodyLimit {
		return "", nil, nil, errors.New("card body is too large once parsed")
	}
	return out, scripts, cardFields(again), nil
}

func cardText(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style" || n.Data == "select" || n.Data == "textarea") {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return cardLabel(b.String())
}

// cardLabel makes text from a card fit for a terminal line: printable, one line, short.
func cardLabel(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > 80 {
		s = string(r[:79]) + "…"
	}
	return s
}

// cardFields reads the named form controls and their labels where the markup states them. It is
// used only where no window can be opened, to tell the person what the card would have asked.
func cardFields(nodes []*html.Node) []cardField {
	labelFor := map[string]string{}
	var all []*html.Node
	var index func(*html.Node)
	index = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Namespace == "" {
			all = append(all, n)
			if id, ok := cardAttr(n, "for"); ok && n.Data == "label" {
				labelFor[id] = cardText(n)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			index(c)
		}
	}
	for _, n := range nodes {
		index(n)
	}
	label := func(n *html.Node) string {
		if id, ok := cardAttr(n, "id"); ok && labelFor[id] != "" {
			return labelFor[id]
		}
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Type == html.ElementNode && p.Data == "label" {
				return cardText(p)
			}
		}
		return ""
	}
	group := func(n *html.Node) string {
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Type == html.ElementNode && p.Data == "fieldset" {
				for c := p.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && c.Data == "legend" {
						return cardText(c)
					}
				}
			}
		}
		return ""
	}
	marks := func(n *html.Node, s string) string {
		for _, m := range [][2]string{{"data-card-recommended", "recommended"}, {"data-card-current", "current"}, {"data-card-write-in", "write-in"}} {
			if _, ok := cardAttr(n, m[0]); ok {
				s += " (" + m[1] + ")"
			}
		}
		return s
	}
	var fields []cardField
	at := map[string]int{}
	add := func(name, kind, text, option string) {
		name = cardLabel(name)
		if name == "" {
			return
		}
		i, ok := at[name]
		if !ok {
			i = len(fields)
			at[name] = i
			fields = append(fields, cardField{Name: name, Kind: kind, Label: text})
		}
		if option != "" && len(fields[i].Options) < 12 {
			fields[i].Options = append(fields[i].Options, option)
		}
	}
	for _, n := range all {
		name, ok := cardAttr(n, "name")
		if !ok {
			continue
		}
		switch n.Data {
		case "textarea":
			add(name, "text", label(n), "")
		case "select":
			add(name, "choice", label(n), "")
			var options func(*html.Node)
			options = func(p *html.Node) {
				for c := p.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && c.Data == "option" {
						add(name, "choice", "", marks(c, cardText(c)))
					} else {
						options(c)
					}
				}
			}
			options(n)
		case "input":
			kind, _ := cardAttr(n, "type")
			switch strings.ToLower(strings.TrimSpace(kind)) {
			case "radio":
				text := label(n)
				if text == "" {
					text, _ = cardAttr(n, "value")
				}
				add(name, "choice", group(n), marks(n, cardLabel(text)))
			case "checkbox":
				add(name, "toggle", marks(n, label(n)), "")
			case "hidden", "submit", "button", "reset", "image", "file":
			default:
				add(name, "text", label(n), "")
			}
		}
		if len(fields) >= cardAnswerLimit {
			break
		}
	}
	return fields
}
