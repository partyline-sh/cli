package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// Where no window can be opened (SSH without forwarding, a headless machine): a card that asks goes
// to the terminal panel, and a note is written to a file.

// inTerminal asks a card where no window can be opened: the existing terminal panel with the
// card's title, what its form controls would have asked, and its actions. The fields themselves
// cannot be filled in there, and the result says so.
func (d *cardDesk) inTerminal(ctx context.Context, doc *cardDoc) (string, error) {
	call, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(d.life, cancel)
	defer stop()
	p := panelPresentation{Show: true, panelQuestion: panelQuestion{Kind: "text", Question: doc.Title}, Actions: doc.Actions}
	for _, a := range doc.Actions {
		p.Options = append(p.Options, a.Label)
	}
	var names []string
	if len(doc.Fields) > 0 {
		lines := []string{"This card has fields that cannot be filled in here (no window can be opened):"}
		for _, f := range doc.Fields {
			names = append(names, f.Name)
			lines = append(lines, "  "+f.line())
		}
		p.Body = strings.Join(append(lines, "Pick an action below, and answer the fields in chat."), "\n")
	}
	text, err := cardPresent(call, d.pane, p)
	if err != nil {
		return "", err
	}
	var r cardResult
	if json.Unmarshal([]byte(text), &r) != nil {
		return "", errors.New("invalid terminal reply")
	}
	r.Display = "terminal"
	r.Detail = "No window can be opened here, so the card's actions were asked in the terminal panel."
	if len(names) > 0 {
		r.Detail += " Its fields were not collected: " + strings.Join(names, ", ") + ". Ask for them in chat if you need them."
	}
	return r.text(), nil
}

// cardTerminalReply turns the terminal panel's selection into the card's result.
func cardTerminalReply(actions []cardAction, index int) (string, error) {
	if index == -1 {
		return cardResult{Status: "dismissed", Display: "terminal"}.text(), nil
	}
	if index < 0 || index >= len(actions) {
		return "", errors.New("invalid card action")
	}
	return cardResult{Action: actions[index].ID, Display: "terminal"}.text(), nil
}

// line is one field as the terminal panel lists it.
func (f cardField) line() string {
	s := f.Name
	if f.Label != "" && f.Label != f.Name {
		s = f.Label + " [" + f.Name + "]"
	}
	switch {
	case len(f.Options) > 0:
		return s + ": " + strings.Join(f.Options, " / ")
	case f.Kind == "toggle":
		return s + " (yes or no)"
	}
	return s + " (text)"
}

// cardToFile is Show where no window can be opened: the card as one file the person can open in
// any browser, sealed as on the local page server (no card script runs), and its path.
func cardToFile(doc *cardDoc) (string, error) {
	path, err := cardScratchFile("card-*.html")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(cardHostDocument(doc, nil, 1, "file")), 0o600); err != nil {
		return "", err
	}
	r := cardResult{Status: "written", Display: "file", Path: path,
		Detail: "No window can be opened here, so the card was written to a file. Tell the person its path; it opens in any browser."}
	if len(doc.Scripts) > 0 {
		r.Detail += " The card's scripts do not run there."
	}
	return r.text(), nil
}
