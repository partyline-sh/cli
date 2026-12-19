package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/clispec"
)

// usageMoney matches anything about money: a cost or price word or field, or a currency sign.
var usageMoney = regexp.MustCompile(`(?i)cost|pric(e|ing)|dollar|usd|[$€£¥]`)

// Usage shows tokens only (owner's decision, 2026-12-06): nothing the command prints, the page's
// API answers with, or the page's own files hold says anything about money.
func TestUsageShowsNoCost(t *testing.T) {
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/loop-tree") // its records hold an engine-reported cost
	o := newOpencodeFixture(t, f.home)
	o.assistant("msg-1", "oc-1", "secure-large", 9, 0.75, 100, 20, 5, 300, 40, true) // so does this message
	clean := func(what, text string) {
		t.Helper()
		if text == "" {
			t.Errorf("%s: nothing to check", what)
		}
		// The account's home is a temporary folder named after this test, and the test's name has
		// the word in it. A long temp root (the release runner's) makes the printed path too long
		// to show whole, so it is cut short and no longer matches the home: drop the name itself.
		text = strings.ReplaceAll(text, f.home, "~")
		text = strings.ReplaceAll(text, t.Name(), "this-test")
		if at := usageMoney.FindStringIndex(text); at != nil {
			t.Errorf("%s says %q: ...%s...", what, text[at[0]:at[1]], text[max(0, at[0]-80):min(len(text), at[1]+80)])
		}
	}

	for _, by := range usageBys {
		rep := f.report(by, 7)
		if rep.Total == (usageTokens{}) || len(rep.Rows) == 0 {
			t.Fatalf("--by %s: the fixture reports nothing", by)
		}
		var text bytes.Buffer
		usagePrint(&text, rep)
		clean("ptln usage --by "+by, text.String())
		b, _ := json.Marshal(rep)
		clean("ptln usage --json --by "+by, string(b))
	}
	if rows := f.rows("engine"); rows["opencode"] != (usageTokens{100, 40, 300, 25}) {
		t.Errorf("opencode's tokens changed with its cost left unread: %+v", rows["opencode"])
	}

	w := newWebFixture(t)
	cookie := w.open()
	for _, path := range []string{"/api/page?since=30d", "/api/usage?by=session", "/api/usage?by=model"} {
		res, body := w.do(webAsk{path: path, cookie: cookie})
		if res.StatusCode != 200 || !strings.Contains(body, `"rows"`) {
			t.Fatalf("%s: %d %q", path, res.StatusCode, body)
		}
		clean("the page's API "+path, body)
	}
	// Check the actual Usage page and every asset it loads, including shared scripts.
	// Inbox, Jobs and Machines display execution estimates in their own scripts.
	html, err := localPageFiles.ReadFile("localpage/index.html")
	if err != nil {
		t.Fatal(err)
	}
	clean("embedded usage page", string(html))
	assets := regexp.MustCompile(`(?i)(?:href|src)\s*=\s*["']/static/([^"'?#]+)`).FindAllSubmatch(html, -1)
	if len(assets) < 5 {
		t.Fatalf("only %d usage assets were checked", len(assets))
	}
	for _, asset := range assets {
		path := "localpage/" + string(asset[1])
		b, err := localPageFiles.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		clean("embedded "+path, string(b))
	}

	// The command's own help, and the documented surfaces.
	clean("usage's usage line", usageUsage)
	if _, _, err := usageArgs([]string{"prices"}); err == nil {
		t.Error("`ptln usage prices` is still accepted")
	}
	for _, c := range clispec.Commands {
		if c.Name == "usage" {
			b, _ := json.Marshal(c)
			clean("the registry's usage entry", string(b))
		}
	}
	for _, doc := range presentDocs(t, "docs/partyline.1", "docs/reference/cli.md", "web/public/llms-full.txt", "web/src/app/(marketing)/docs/cli/page.mdx") {
		b, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`(?i)usage[_ ]prices|API\\?-equivalent|unpriced|price table|cost_source|total_cost`).FindString(string(b)); m != "" {
			t.Errorf("%s still says %q", doc, m)
		}
	}

	// A usage_prices key left in a settings file breaks nothing: it loads, and a save drops it and
	// changes no other setting.
	path := filepath.Join(f.home, ".partyline", "settings.json")
	f.write(path, `{"ask_me":true,"usage_auto_min_left":20,"usage_prices":[{"model":"acme/secure-*","input":3,"output":15,"recorded":"2026-01-31"}]}`)
	before, err := loadSettings()
	if err != nil || !before.AskMe || before.UsageAutoMinLeft == nil || *before.UsageAutoMinLeft != 20 {
		t.Fatalf("settings with usage_prices did not load: %+v %v", before, err)
	}
	var said bytes.Buffer
	usagePrint(&said, f.report("day", 7))
	clean("usage with usage_prices in settings", said.String())
	if strings.Contains(said.String(), "usage_prices") {
		t.Error("usage warns about usage_prices")
	}
	if err := saveSettings(before); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(path)
	after, err := loadSettings()
	if err != nil || strings.Contains(string(saved), "usage_prices") || !reflect.DeepEqual(before, after) {
		t.Errorf("after a save: err=%v, settings changed=%v, file:\n%s", err, !reflect.DeepEqual(before, after), saved)
	}
}
