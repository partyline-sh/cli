package main

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The guide is what an agent reads before it writes a card, so what it says has to be true: its
// examples are cards Partyline accepts, and the docs page carries the same text.
func TestShowGuide(t *testing.T) {
	var out bytes.Buffer
	if err := showRun(&out, []string{"guide"}); err != nil || out.String() != showGuide {
		t.Fatalf("ptln show guide: %v", err)
	}
	for _, args := range [][]string{nil, {"card"}, {"guide", "more"}} {
		if err := showRun(&out, args); err == nil || !strings.Contains(err.Error(), "ptln show guide") {
			t.Errorf("ptln show %v: %v", args, err)
		}
	}
	for _, said := range []string{
		"## Which to use", "kind `image`", "kind `app`", "Do not style a card to look finished",
		"never rely on the network", "`data-card-recommended`", "`data-card-current`", "`data-card-write-in`",
		"card.setAnswer(", "A wireframe with a pick", "A trade-off question", "A chart, drawn as inline SVG",
		"MIT-licensed Infinitary cards",
	} {
		if !strings.Contains(showGuide, said) {
			t.Errorf("the guide no longer says %q", said)
		}
	}
	// The limits the guide states are the limits in the code.
	for _, said := range []string{"at most 256 KiB", "At most six", "320 to 1600", "default is 720", "at most 8192 characters each, at most 64 names"} {
		if !strings.Contains(showGuide, said) {
			t.Errorf("the guide no longer says %q", said)
		}
	}
	if cardBodyLimit != 256<<10 || cardActionLimit != 6 || cardDefaultWidth != 720 || cardAnswerValue != 8192 || cardAnswerLimit != 64 {
		t.Error("a limit changed: the guide states the old one")
	}

	// Each example is a tool call that is accepted as written.
	blocks := regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(showGuide, -1)
	if len(blocks) != 3 {
		t.Fatalf("the guide has %d examples, want three", len(blocks))
	}
	var marked, scripts int
	for i, b := range blocks {
		if len(b[1]) > 1100 {
			t.Errorf("example %d is %d bytes: the examples are meant to be short", i+1, len(b[1]))
		}
		var call struct {
			Kind     string
			Question string
			Card     *cardRequest
		}
		dec := json.NewDecoder(strings.NewReader(b[1]))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&call); err != nil || call.Kind != "card" || call.Card == nil {
			t.Fatalf("example %d is not a card call: %v", i+1, err)
		}
		d, err := call.Card.accept()
		if err != nil {
			t.Fatalf("example %d is refused: %v", i+1, err)
		}
		scripts += len(d.Scripts)
		for _, f := range d.Fields {
			marked += strings.Count(strings.Join(f.Options, " "), "(")
		}
		for _, outside := range []string{"http://", "https://", "src=", "href=", "url(", "onclick", "onload"} {
			if strings.Contains(d.Body, outside) {
				t.Errorf("example %d relies on %q", i+1, outside)
			}
		}
		if call.Question != "" {
			if err := (panelQuestion{Kind: "card", Question: call.Question, Card: call.Card}).validate(); err != nil {
				t.Errorf("example %d is refused by ask: %v", i+1, err)
			}
		}
	}
	if marked != 3 {
		t.Errorf("the examples show %d markers, want recommended, current and write-in", marked)
	}

	// The docs page is the guide, under its audit header.
	for _, path := range presentDocs(t, "web/src/app/(marketing)/docs/cards/page.mdx") {
		page, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), showGuide) || !strings.HasPrefix(string(page), "{/* covers: [cli:show] */}\n") {
			t.Errorf("%s does not carry the guide as `ptln show guide` prints it", path)
		}
	}
	// Outside code, MDX reads < and { as markup: the guide keeps them in code spans and fences.
	prose := regexp.MustCompile("(?s)```.*?```").ReplaceAllString(showGuide, "")
	prose = regexp.MustCompile("`[^`\n]*`").ReplaceAllString(prose, "")
	if i := strings.IndexAny(prose, "<{"); i >= 0 {
		t.Errorf("the guide has markup outside code near %q", prose[max(0, i-30):min(len(prose), i+30)])
	}
}
