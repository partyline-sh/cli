package main

// The cost beside the tokens. It is computed per index row, from that row's model and classes, and
// only then added up, so a day or a project that mixes models is priced model by model. A row the
// engine reported a cost for (opencode, a loop's Claude run) uses that cost as it is. Anything
// with no price is left out of the sum and counted as unpriced tokens: never as zero.

const usageCostLabel = "API-equivalent"

// usageCost is the cost of a report row or total.
type usageCost struct {
	// Cost is null when nothing behind the row has a price or a reported cost.
	Cost *float64 `json:"cost"`
	// Source says where Cost came from: estimated (the price table), reported (the engine), or both.
	Source string `json:"cost_source,omitempty"`
	// Reported is the part of Cost the engine reported.
	Reported float64 `json:"reported_cost,omitempty"`
	// Unpriced is what Cost leaves out: tokens of a model or class with no price.
	Unpriced *usageTokens `json:"unpriced_tokens,omitempty"`

	estimated, reported bool
}

// add counts one index row.
func (c *usageCost) add(table usagePriceTable, r usageRow) {
	dollars := r.Reported // used as reported, including a reported zero
	if !r.CostReported {
		price, ok := table.find(usageModelName(r.Model))
		if ok {
			dollars, ok = price.estimate(r.usageTokens)
		}
		if !ok {
			if r.usageTokens != (usageTokens{}) {
				if c.Unpriced == nil {
					c.Unpriced = &usageTokens{}
				}
				c.Unpriced.add(r.usageTokens)
			}
			return
		}
	}
	if c.Cost == nil {
		c.Cost = new(float64)
	}
	*c.Cost += dollars
	if r.CostReported {
		c.Reported += dollars
		c.reported = true
	} else {
		c.estimated = true
	}
	switch {
	case c.reported && c.estimated:
		c.Source = "estimated and reported"
	case c.reported:
		c.Source = "reported"
	default:
		c.Source = "estimated"
	}
}
