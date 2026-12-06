package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// usePrices ships an invented price table for the test. The figures are made up.
func usePrices(t *testing.T, table string) {
	t.Helper()
	prev := usageShippedPrices
	t.Cleanup(func() { usageShippedPrices = prev })
	var prices []usagePrice
	if err := json.Unmarshal([]byte(table), &prices); err != nil {
		t.Fatal(err)
	}
	usageShippedPrices = func() []usagePrice { return prices }
}

const fixturePrices = `[
	{"model":"acme/secure-large","input":3,"cache_write":3.75,"cache_read":0.3,"output":15,"recorded":"2026-01-31"},
	{"model":"acme/coder*","input":2,"cache_read":0.5,"output":10,"recorded":"2026-02-15"}
]`

func TestUsageCostNeverTreatsUnpricedAsFree(t *testing.T) {
	near := func(got *float64, want float64) bool { return got != nil && math.Abs(*got-want) < 1e-12 }
	lines := func(rep usageReport) map[string]usageLine {
		out := map[string]usageLine{}
		for _, l := range rep.Rows {
			out[l.Key] = l
		}
		return out
	}

	t.Run("cost per class and in total, by hand", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		usePrices(t, fixturePrices)
		// One class at a time, then together: 100 input at 3, 20 cache writes at 3.75, 300 cache reads at 0.3, 50 output at 15, per million.
		table, _ := usagePrices()
		price, ok := table.find("acme/secure-large")
		if !ok {
			t.Fatal("no price for acme/secure-large")
		}
		for _, c := range []struct {
			tok  usageTokens
			want float64
		}{
			{usageTokens{Input: 100}, 0.0003}, {usageTokens{CacheWrite: 20}, 0.000075}, {usageTokens{CacheRead: 300}, 0.00009},
			{usageTokens{Output: 50}, 0.00075}, {usageTokens{100, 20, 300, 50}, 0.001215},
		} {
			if got, ok := price.estimate(c.tok); !ok || !near(&got, c.want) {
				t.Errorf("estimate(%+v) = %v, %v; want %v", c.tok, got, ok, c.want)
			}
		}
		m := lines(f.report("model", 7))
		// acme/coder* has no cache-write price; these rows have no cache writes, so they are priced.
		for model, want := range map[string]float64{"acme/secure-large": 0.001215, "acme/coder": 0.0019, "acme/coder-mini": 0.0015} {
			if l := m[model]; !near(l.Cost, want) || l.Source != "estimated" || l.Unpriced != nil {
				t.Errorf("%s cost = %+v, want %v estimated", model, l.usageCost, want)
			}
		}
		// The model with no entry: null, and its tokens are counted as unpriced, not as free.
		small := m["acme/secure-small"]
		if small.Cost != nil || small.Unpriced == nil || *small.Unpriced != (usageTokens{11, 2, 8, 11}) {
			t.Errorf("unpriced model = %+v", small.usageCost)
		}
		rep := f.report("day", 7)
		if !near(rep.TotalCost.Cost, 0.004615) || rep.TotalCost.Unpriced == nil || *rep.TotalCost.Unpriced != (usageTokens{11, 2, 8, 11}) {
			t.Errorf("total cost = %+v, want 0.004615 with 11, 2, 8, 11 unpriced", rep.TotalCost)
		}
		if p := rep.Prices; p.Label != "API-equivalent" || p.Recorded != "2026-02-15" || p.Entries != 2 || len(p.Ignored) != 0 {
			t.Errorf("prices = %+v", rep.Prices)
		}
		out, _ := json.Marshal(f.report("model", 7))
		if !strings.Contains(string(out), `{"key":"acme/secure-small","tokens":{"input":11,"cache_write":2,"cache_read":8,"output":11},"cost":null,"unpriced_tokens":{"input":11,"cache_write":2,"cache_read":8,"output":11}}`) {
			t.Errorf("--json for the unpriced model: %s", out)
		}
		var text strings.Builder
		usagePrint(&text, f.report("model", 7))
		for _, want := range []string{"API-equivalent cost", "prices recorded 2026-02-15", "Unpriced, and in no cost above: 11 input, 2 cache write, 8 cache read, 11 output tokens", "<$0.01+"} {
			if !strings.Contains(text.String(), want) {
				t.Errorf("text lacks %q:\n%s", want, text.String())
			}
		}
		for _, line := range strings.Split(text.String(), "\n") {
			if strings.Contains(line, "acme/secure-small") && strings.Contains(line, "$") {
				t.Errorf("the unpriced model's cell is not blank: %q", line)
			}
		}
	})

	t.Run("a class with no price makes the row unpriced", func(t *testing.T) {
		f := newUsageFixture(t)
		usePrices(t, fixturePrices)
		f.write(f.claudeFile("sess-w"), claudeUsageLine("2026-03-03T17:00:00Z", "req-w", "acme/coder", "/work/alpha", 100, 7, 0, 10))
		l := lines(f.report("model", 7))["acme/coder"]
		if l.Cost != nil || l.Unpriced == nil || *l.Unpriced != (usageTokens{100, 7, 0, 10}) {
			t.Errorf("cost = %+v", l.usageCost)
		}
	})

	t.Run("settings override the shipped table and say so", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		usePrices(t, fixturePrices)
		f.write(filepath.Join(f.home, ".partyline", "settings.json"), `{"ask_me":true,"usage_prices":[
			{"model":"acme/secure-large","input":30,"cache_write":37.5,"cache_read":3,"output":150,"recorded":"2026-03-01"},
			{"model":"acme/secure-small","input":1,"cache_write":1,"cache_read":1,"output":1}]}`)
		m := lines(f.report("model", 7))
		if !near(m["acme/secure-large"].Cost, 0.01215) || !near(m["acme/secure-small"].Cost, 0.000032) {
			t.Errorf("large = %+v, small = %+v", m["acme/secure-large"].usageCost, m["acme/secure-small"].usageCost)
		}
		if rep := f.report("day", 7); rep.TotalCost.Unpriced != nil || !near(rep.TotalCost.Cost, 0.01215+0.000032+0.0019+0.0015) {
			t.Errorf("total = %+v", rep.TotalCost)
		}
		var table bytes.Buffer
		usagePricesPrint(&table, false)
		var fromSettings, shipped int
		for _, line := range strings.Split(table.String(), "\n") {
			if strings.Contains(line, "acme/secure-large") && strings.HasSuffix(line, "settings") && strings.Contains(line, " 30 ") {
				fromSettings++
			}
			if strings.Contains(line, "acme/coder*") && strings.HasSuffix(line, "shipped") {
				shipped++
			}
		}
		if fromSettings != 1 || shipped != 1 {
			t.Errorf("`ptln usage prices`:\n%s", table.String())
		}
		// A settings screen saving its own fields keeps the prices.
		s, err := loadSettings()
		if err != nil {
			t.Fatal(err)
		}
		s.UsagePrices = nil
		if err := saveSettings(s); err != nil {
			t.Fatal(err)
		}
		if again, _ := usagePrices(); len(again) != 4 {
			t.Errorf("saving settings dropped usage_prices: %+v", again)
		}
	})

	t.Run("a bad usage_prices breaks nothing else, and usage says what it ignored", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		usePrices(t, fixturePrices)
		path := filepath.Join(f.home, ".partyline", "settings.json")
		for name, c := range map[string]struct {
			value   string
			ignored []string
			entries int
		}{
			"the wrong JSON type": {`"three dollars"`, []string{"usage_prices in settings is not a list of entries"}, 2},
			"bad entries beside a good one": {`[{"model":"acme/secure-small","input":1,"cache_write":1,"cache_read":1,"output":1},
				{"model":"acme/secure-large","input":-3},{"input":2},{"model":"acme/coder","output":"ten"},7]`,
				[]string{"usage_prices entry 2 (acme/secure-large): it has a negative price", "usage_prices entry 3: it has no model",
					"usage_prices entry 4 (acme/coder): json: cannot unmarshal string", "usage_prices entry 5: json: cannot unmarshal number"}, 3},
		} {
			f.write(path, `{"ask_me":true,"disputes":"arbiter","usage_prices":`+c.value+`}`)
			// Everything else that reads or saves settings is untouched by it.
			s, err := loadSettings()
			if err != nil || !s.AskMe || s.Disputes != "arbiter" {
				t.Fatalf("%s: loadSettings = %+v, %v", name, s, err)
			}
			if err := s.validate(); err != nil {
				t.Errorf("%s: validate: %v", name, err)
			}
			s.AskMe = false
			if err := saveSettings(s); err != nil {
				t.Fatalf("%s: saveSettings: %v", name, err)
			}
			var saved map[string]json.RawMessage
			var want, got any
			b, _ := os.ReadFile(path)
			if json.Unmarshal(b, &saved) != nil || json.Unmarshal([]byte(c.value), &want) != nil || json.Unmarshal(saved["usage_prices"], &got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: the save did not keep usage_prices as written: %s", name, b)
			}
			if _, ok := saved["ask_me"]; ok {
				t.Errorf("%s: the save did not take the other field: %s", name, b)
			}
			// Usage names what it ignored, uses the rest, and does not show the lot as unpriced.
			rep := f.report("model", 7)
			if len(rep.Prices.Ignored) != len(c.ignored) || rep.Prices.Entries != c.entries {
				t.Fatalf("%s: prices = %+v", name, rep.Prices)
			}
			for i, why := range c.ignored {
				if !strings.HasPrefix(rep.Prices.Ignored[i], why) {
					t.Errorf("%s: ignored[%d] = %q, want %q", name, i, rep.Prices.Ignored[i], why)
				}
			}
			if l := lines(rep)["acme/secure-large"]; !near(l.Cost, 0.001215) {
				t.Errorf("%s: the shipped price was not used beside the bad entries: %+v", name, l.usageCost)
			}
			var text, table bytes.Buffer
			usagePrint(&text, rep)
			usagePricesPrint(&table, false)
			for _, out := range []string{text.String(), table.String()} {
				if !strings.Contains(out, "Ignored in ") || !strings.Contains(out, c.ignored[0]) || !strings.Contains(out, "give no price until they are fixed") {
					t.Errorf("%s: the output does not say what was ignored:\n%s", name, out)
				}
			}
		}
		// Settings that cannot be read at all: usage says so and still reports.
		f.write(path, `{not json`)
		rep := f.report("model", 7)
		if len(rep.Prices.Ignored) != 1 || !strings.HasPrefix(rep.Prices.Ignored[0], "settings could not be read") || !near(lines(rep)["acme/secure-large"].Cost, 0.001215) {
			t.Errorf("unreadable settings: %+v", rep.Prices)
		}
	})

	t.Run("a reported cost is used as it is and labelled", func(t *testing.T) {
		f := newUsageFixture(t)
		usePrices(t, `[{"model":"acme/*","input":1000,"cache_write":1000,"cache_read":1000,"output":1000,"recorded":"2026-01-31"}]`)
		o := newOpencodeFixture(t, f.home)
		o.assistant("msg-1", "oc-1", "secure-large", 9, 0.5, 100, 20, 5, 300, 40, true)
		f.loopFixture("a1b2c3", "/work/loop-tree")
		m := lines(f.report("kind", 7))
		if l := m["interactive"]; !near(l.Cost, 0.5) || l.Source != "reported" || !near(&l.Reported, 0.5) {
			t.Errorf("opencode row = %+v, want the reported 0.5, not an estimate", l.usageCost)
		}
		if l := m["arbiter"]; !near(l.Cost, 0.25) || l.Source != "reported" {
			t.Errorf("arbiter row = %+v", l.usageCost)
		}
		if l := m["decider"]; !near(l.Cost, 0.555) || l.Source != "estimated" { // 50 + 500 + 5 tokens at 1000 per million
			t.Errorf("decider row = %+v", l.usageCost)
		}
		var text strings.Builder
		usagePrint(&text, f.report("kind", 7))
		if !strings.Contains(text.String(), "$0.50 reported") || !strings.Contains(text.String(), "$0.75 of the total was reported by the engine, not estimated.") {
			t.Errorf("text:\n%s", text.String())
		}
	})

	t.Run("a reported cost of zero is a reported cost, not a missing price", func(t *testing.T) {
		f := newUsageFixture(t)
		usePrices(t, `[{"model":"acme/priced","input":1000,"cache_write":1000,"cache_read":1000,"output":1000,"recorded":"2026-01-31"}]`)
		o := newOpencodeFixture(t, f.home)
		o.assistant("msg-free", "oc-1", "priced", 9, 0, 100, 20, 0, 0, 0, true)      // the engine says it cost nothing
		o.assistant("msg-nomodel", "oc-2", "unlisted", 9, 0, 100, 20, 0, 0, 0, true) // also zero, for a model with no price
		// A message with no cost at all falls to the price table.
		if _, err := o.db.Exec(`INSERT INTO message VALUES ('msg-nocost', 'oc-3', 1772467200000, 1772467200000,
			'{"role":"assistant","providerID":"acme","modelID":"priced","tokens":{"input":1000,"output":0,"reasoning":0,"cache":{"read":0,"write":0}},"path":{"cwd":"/work/delta"},"time":{"created":1772467200000,"completed":1772467205000}}')`); err != nil {
			t.Fatal(err)
		}
		m := lines(f.report("session", 7))
		for _, id := range []string{"oc-1", "oc-2"} {
			if l := m[id]; !near(l.Cost, 0) || l.Source != "reported" || l.Unpriced != nil {
				t.Errorf("%s = %+v, want a reported cost of 0", id, l.usageCost)
			}
		}
		if l := m["oc-3"]; !near(l.Cost, 1) || l.Source != "estimated" {
			t.Errorf("oc-3 = %+v, want an estimate of 1", l.usageCost)
		}
		rep := f.report("day", 7)
		if !near(rep.TotalCost.Cost, 1) || rep.TotalCost.Source != "estimated and reported" || rep.TotalCost.Unpriced != nil {
			t.Errorf("total = %+v", rep.TotalCost)
		}
		var text strings.Builder
		usagePrint(&text, f.report("session", 7))
		if !strings.Contains(text.String(), "$0.00 reported") {
			t.Errorf("text:\n%s", text.String())
		}
	})

	t.Run("with an empty table everything is unpriced and nothing costs zero", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		if len(usageShippedPrices()) != 0 {
			t.Skip("the shipped table has entries; the empty case is covered by the fixture tables")
		}
		for _, by := range usageBys {
			rep := f.report(by, 7)
			out, _ := json.Marshal(rep)
			if strings.Contains(string(out), `"cost":0`) || rep.TotalCost.Cost != nil || rep.TotalCost.Unpriced == nil || *rep.TotalCost.Unpriced != rep.Total {
				t.Errorf("--by %s: %s", by, out)
			}
			for _, l := range rep.Rows {
				if l.Cost != nil || (l.Tokens != (usageTokens{}) && (l.Unpriced == nil || *l.Unpriced != l.Tokens)) {
					t.Errorf("--by %s row %s = %+v", by, l.Key, l.usageCost)
				}
			}
			var text strings.Builder
			usagePrint(&text, rep)
			if strings.Contains(text.String(), "$") || !strings.Contains(text.String(), "the price table shipped with this version is empty") {
				t.Errorf("--by %s text shows a cost:\n%s", by, text.String())
			}
		}
		var table bytes.Buffer
		usagePricesPrint(&table, false)
		if !strings.Contains(table.String(), "every model is unpriced") {
			t.Errorf("`ptln usage prices`:\n%s", table.String())
		}
	})

	t.Run("the shipped table is well formed", func(t *testing.T) {
		for _, p := range usageShippedPrices() {
			if err := p.validate(); err != nil || p.Recorded == "" {
				t.Errorf("%+v: %v", p, err)
			}
		}
		if _, err := os.Stat("usage_prices.json"); err != nil {
			t.Error(err)
		}
	})

	t.Run("the page's API rows include cost", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		usePrices(t, fixturePrices)
		w := newWebFixture(t)
		res, body := w.do(webAsk{path: "/api/usage?by=model", cookie: w.open()})
		var rep usageReport
		if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &rep) != nil {
			t.Fatalf("%d %q", res.StatusCode, body)
		}
		m := lines(rep)
		if !near(m["acme/secure-large"].Cost, 0.001215) || m["acme/secure-small"].Cost != nil || !strings.Contains(body, `"cost":null`) || rep.Prices.Recorded != "2026-02-15" || rep.Prices.Label != "API-equivalent" {
			t.Errorf("API rows: %s", body)
		}
		if page, _ := localPageFiles.ReadFile("localpage/page.js"); !bytes.Contains(page, []byte("unpriced")) || !bytes.Contains(page, []byte("prices.label")) {
			t.Error("the page does not show cost, the unpriced tokens or the price table's label")
		}
	})
}
