package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// The price table behind the API-equivalent cost: what the same tokens would cost per token, for a
// person on a subscription. It ships in the binary (usage_prices.json) and `usage_prices` in
// settings overrides or adds entries. Nothing here fetches a price, and no price is assumed: a
// model with no entry, or a class with no price, is unpriced, never free.

type usagePrice struct {
	Model      string   `json:"model"`                 // a model id; * stands for any run of characters
	Input      *float64 `json:"input,omitempty"`       // US dollars per million tokens
	CacheWrite *float64 `json:"cache_write,omitempty"` //
	CacheRead  *float64 `json:"cache_read,omitempty"`  //
	Output     *float64 `json:"output,omitempty"`      //
	Recorded   string   `json:"recorded,omitempty"`    // the date the prices were recorded, 2006-01-02
	Source     string   `json:"source,omitempty"`      // "settings" or "shipped"; set when the table is put together
}

//go:embed usage_prices.json
var usagePricesShipped []byte

// usageShippedPrices is the table in the binary.
var usageShippedPrices = func() []usagePrice {
	var file struct {
		Prices []usagePrice `json:"prices"`
	}
	if err := json.Unmarshal(usagePricesShipped, &file); err != nil {
		panic("usage_prices.json: " + err.Error())
	}
	return file.Prices
}

func (p usagePrice) validate() error {
	if strings.TrimSpace(p.Model) == "" {
		return fmt.Errorf("usage_prices: it has no model")
	}
	for _, v := range []*float64{p.Input, p.CacheWrite, p.CacheRead, p.Output} {
		if v != nil && *v < 0 {
			return fmt.Errorf("usage_prices: it has a negative price")
		}
	}
	return nil
}

func (p usagePrice) matches(model string) bool {
	if !strings.Contains(p.Model, "*") {
		return p.Model == model
	}
	parts := strings.Split(p.Model, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	ok, _ := regexp.MatchString("^"+strings.Join(parts, ".*")+"$", model)
	return ok
}

// usagePriceTable is the effective table: settings entries first, so they win, then the shipped ones.
type usagePriceTable []usagePrice

// usagePrices is the table in effect, and what in settings was ignored and why. A bad entry is
// never used and never breaks anything: it is named, so the person is not left wondering why a
// model they priced shows as unpriced.
func usagePrices() (table usagePriceTable, ignored []string) {
	s, err := loadSettings()
	if err != nil {
		ignored = append(ignored, "settings could not be read, so no prices were taken from them: "+err.Error())
	}
	if raw := s.UsagePrices; len(raw) > 0 && string(raw) != "null" {
		var entries []json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			ignored = append(ignored, "usage_prices in settings is not a list of entries")
		}
		for i, entry := range entries {
			var p usagePrice
			err := json.Unmarshal(entry, &p)
			if err == nil {
				err = p.validate()
			}
			if err != nil {
				name := fmt.Sprintf("usage_prices entry %d", i+1)
				if p.Model != "" {
					name += " (" + p.Model + ")"
				}
				ignored = append(ignored, name+": "+strings.TrimPrefix(err.Error(), "usage_prices: "))
				continue
			}
			p.Source = "settings"
			table = append(table, p)
		}
	}
	for _, p := range usageShippedPrices() {
		p.Source = "shipped"
		table = append(table, p)
	}
	return table, ignored
}

// find is the first entry that names the model.
func (t usagePriceTable) find(model string) (usagePrice, bool) {
	for _, p := range t {
		if p.matches(model) {
			return p, true
		}
	}
	return usagePrice{}, false
}

// recorded is the newest date in the shipped table, or "" when it is empty.
func (t usagePriceTable) recorded() string {
	newest := ""
	for _, p := range t {
		if p.Source == "shipped" && p.Recorded > newest {
			newest = p.Recorded
		}
	}
	return newest
}

// estimate is what tok would cost at p's prices. It is not ok when tok has tokens of a class p has
// no price for.
func (p usagePrice) estimate(tok usageTokens) (dollars float64, ok bool) {
	for _, c := range []struct {
		tokens int64
		price  *float64
	}{{tok.Input, p.Input}, {tok.CacheWrite, p.CacheWrite}, {tok.CacheRead, p.CacheRead}, {tok.Output, p.Output}} {
		if c.tokens == 0 {
			continue
		}
		if c.price == nil {
			return 0, false
		}
		dollars += float64(c.tokens) * *c.price / 1_000_000
	}
	return dollars, true
}

// usagePricesPrint is `ptln usage prices`: the effective table and where each entry came from.
func usagePricesPrint(w io.Writer, asJSON bool) {
	table, ignored := usagePrices()
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if table == nil {
			table = usagePriceTable{}
		}
		_ = enc.Encode(struct {
			Recorded string          `json:"recorded"`
			Prices   usagePriceTable `json:"prices"`
			Ignored  []string        `json:"ignored,omitempty"`
		}{table.recorded(), table, ignored})
		return
	}
	fmt.Fprintln(w, "API-equivalent prices, US dollars per million tokens. The first entry that matches a model is used.")
	if len(table) == 0 {
		fmt.Fprintln(w, "\nNo prices: the table shipped with this version is empty and settings has none, so every model is unpriced.")
	} else {
		fmt.Fprintf(w, "\n  %-32s %9s %11s %10s %9s  %-10s %s\n", "model", "input", "cache write", "cache read", "output", "recorded", "from")
	}
	price := func(v *float64) string {
		if v == nil {
			return "" // no price is not a price of zero
		}
		return fmt.Sprintf("%.4g", *v)
	}
	for _, p := range table {
		fmt.Fprintf(w, "  %-32s %9s %11s %10s %9s  %-10s %s\n", termSafe(p.Model), price(p.Input), price(p.CacheWrite), price(p.CacheRead), price(p.Output), termSafe(p.Recorded), p.Source)
	}
	usagePrintIgnored(w, ignored)
	fmt.Fprintf(w, "\nAdd or override entries under \"usage_prices\" in %s, for example:\n", shortHome(settingsPath()))
	fmt.Fprintln(w, `  "usage_prices": [{"model": "acme/secure-*", "input": 3, "cache_write": 3.75, "cache_read": 0.3, "output": 15, "recorded": "2026-01-31"}]`)
	fmt.Fprintln(w, "The figures in that example are made up. A class left out has no price: tokens of that class are unpriced, never free.")
}

// usagePrintIgnored names the settings entries that were not used.
func usagePrintIgnored(w io.Writer, ignored []string) {
	if len(ignored) == 0 {
		return
	}
	fmt.Fprintf(w, "\nIgnored in %s (these give no price until they are fixed):\n", shortHome(settingsPath()))
	for _, why := range ignored {
		fmt.Fprintf(w, "  %s\n", termSafe(why))
	}
}
