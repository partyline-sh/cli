package main

import (
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"
)

// A card is a small web page an agent puts in front of the person (docs/plans/cards.md): an HTML
// fragment with inline style and script, shown sealed, with buttons Partyline draws outside it.
// This file is the card as the tools receive it and the limits it is held to.

const (
	cardBodyLimit    = 256 << 10 // bytes of body
	cardScriptLimit  = 32        // distinct inline scripts; each is one hash in the policy
	cardActionLimit  = 6
	cardAnswerLimit  = 64   // named answers
	cardAnswerName   = 128  // characters in a name
	cardAnswerValue  = 8192 // characters in a value
	cardDefaultWidth = 720
)

var cardName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type cardAction struct {
	ID      string `json:"id" jsonschema:"Returned when this button is pressed"`
	Label   string `json:"label"`
	Default bool   `json:"default,omitempty"`
	Danger  bool   `json:"danger,omitempty"`
}

type cardRequest struct {
	ID      string       `json:"id,omitempty" jsonschema:"Send the same id again to replace the open card and keep its answers"`
	Title   string       `json:"title"`
	Body    string       `json:"body" jsonschema:"HTML fragment with inline style and script (scripts run only in the macOS viewer); no network. See ptln show guide"`
	Actions []cardAction `json:"actions,omitempty" jsonschema:"Buttons drawn outside the card. With none the card is a note"`
	Width   int          `json:"width,omitempty" jsonschema:"Card width in CSS pixels, 320 to 1600"`
}

// cardDoc is an accepted card: the body as it will be framed, and what was read from it.
type cardDoc struct {
	ID      string
	Title   string
	Width   int
	Actions []cardAction
	Body    string      // parsed, stripped and written out again (card_html.go)
	Plain   string      // Body with every script removed: what a browser is given (card_page.go)
	Scripts []string    // the text of each inline script, as the browser will hash it
	Fields  []cardField // named form controls, for where no window can be opened
}

func (r cardRequest) accept() (*cardDoc, error) {
	if !panelText(r.Title, 240) {
		return nil, errors.New("card title must contain 1–240 printable characters")
	}
	if r.ID != "" && !cardName.MatchString(r.ID) {
		return nil, errors.New("card id accepts 1–64 letters, digits, dot, dash and underscore")
	}
	d := &cardDoc{ID: r.ID, Title: r.Title, Width: r.Width, Actions: r.Actions}
	if d.Width == 0 {
		d.Width = cardDefaultWidth
	}
	if d.Width < 320 || d.Width > 1600 {
		return nil, errors.New("card width must be between 320 and 1600")
	}
	if len(r.Actions) > cardActionLimit {
		return nil, fmt.Errorf("a card takes at most %d actions", cardActionLimit)
	}
	seen, defaults := map[string]bool{}, 0
	for _, a := range r.Actions {
		if !cardName.MatchString(a.ID) || seen[a.ID] {
			return nil, errors.New("action ids must be distinct and use 1–64 letters, digits, dot, dash and underscore")
		}
		if !panelText(a.Label, 60) {
			return nil, errors.New("action labels must contain 1–60 printable characters")
		}
		seen[a.ID] = true
		if a.Default {
			defaults++
		}
	}
	if defaults > 1 {
		return nil, errors.New("at most one action is the default")
	}
	if r.Body == "" || len(r.Body) > cardBodyLimit {
		return nil, errors.New("card body must be 1 byte to 256 KiB of HTML")
	}
	var err error
	if d.Body, d.Scripts, d.Fields, err = cardBody(r.Body); err != nil {
		return nil, err
	}
	if d.Plain, err = cardPlain(d.Body); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *cardDoc) action(id string) bool {
	for _, a := range d.Actions {
		if a.ID == id {
			return true
		}
	}
	return false
}

// cardAnswers checks what came back from the page before it is handed to the agent: strings only,
// bounded in count and size. The host page applies the same rules (localpage/card/validate.js);
// this is the second look, on the side the card cannot reach.
func cardAnswers(in map[string]string) (map[string]string, error) {
	if len(in) > cardAnswerLimit {
		return nil, errors.New("too many answers")
	}
	out := make(map[string]string, len(in))
	for name, value := range in {
		if name == "" || !utf8.ValidString(name) || !utf8.ValidString(value) ||
			utf8.RuneCountInString(name) > cardAnswerName || utf8.RuneCountInString(value) > cardAnswerValue {
			return nil, errors.New("answer out of bounds")
		}
		out[name] = value
	}
	return out, nil
}
