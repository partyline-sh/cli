package main

import (
	"sort"

	"partyline.sh/partyline/internal/engine"
)

// What `ptln usage` prints, as text or as JSON: the same rows either way.

// usageLine is one row of a report.
type usageLine struct {
	Key    string      `json:"key"`              // the day, model, session id, project or kind
	Engine string      `json:"engine,omitempty"` // session rows
	Folder string      `json:"folder,omitempty"` // session rows: where it last ran; a loop's or job's repository
	Loop   string      `json:"loop,omitempty"`   // session rows: the loop this row is, shown even when its record is gone
	Job    string      `json:"job,omitempty"`    // session rows: the job this row is
	Tokens usageTokens `json:"tokens"`
	usageCost
}

// usageEngine says whether an engine's tokens are in the report. An engine partyline cannot read
// yet is "not reported yet" and carries no tokens: it is never shown as zero.
type usageEngine struct {
	Engine string       `json:"engine"`
	Status string       `json:"status"`           // reported | no history found | not reported | not reported yet
	Reason string       `json:"reason,omitempty"` // why a store was not read
	Tokens *usageTokens `json:"tokens,omitempty"`
}

// usageExcluded counts history files left out of the report because their tokens are already
// counted from the record of the loop or job run they belong to.
type usageExcluded struct {
	Reason string `json:"reason"`
	Files  int    `json:"files"`
}

type usageReport struct {
	By        string      `json:"by"`
	Since     string      `json:"since"` // first local day covered
	Until     string      `json:"until"` // today
	UTCOffset string      `json:"utc_offset"`
	Today     usageTokens `json:"today"`
	Total     usageTokens `json:"total"`    // since..until
	Previous  usageTokens `json:"previous"` // the same number of days before since
	// The API-equivalent cost of today, total and previous; each says what it leaves out.
	TodayCost    usageCost       `json:"today_cost"`
	TotalCost    usageCost       `json:"total_cost"`
	PreviousCost usageCost       `json:"previous_cost"`
	Prices       usagePricesInfo `json:"prices"`
	Rows         []usageLine     `json:"rows"`
	TopModels    []usageLine     `json:"top_models,omitempty"`
	Engines      []usageEngine   `json:"engines"`
	Excluded     []usageExcluded `json:"excluded,omitempty"`
	Index        usageCoverage   `json:"index"`
}

// usagePricesInfo says what the costs were worked out from.
type usagePricesInfo struct {
	Label    string `json:"label"`    // what kind of cost this is: API-equivalent
	Recorded string `json:"recorded"` // the date of the shipped price table; "" when it is empty
	Entries  int    `json:"entries"`  // entries in effect, settings included
	// Ignored names what in settings' usage_prices was not used, and why.
	Ignored []string `json:"ignored,omitempty"`
}

const (
	usageReported    = "reported"
	usageNoHistory   = "no history found"
	usageUnread      = "not reported" // a reader exists and the store could not be read
	usageNotReported = "not reported yet"
)

// usageReaders are the engines whose history is read.
var usageReaders = []string{"claude", "codex", "opencode"}

// usageBuildReport advances the index for at most the budget and reports on it.
func usageBuildReport(q usageQuery) (usageReport, error) {
	reps, err := usageBuildReports([]usageQuery{q})
	if err != nil {
		return usageReport{}, err
	}
	return reps[0], nil
}

// usageAdvanced is called each time the history is read for a report.
var usageAdvanced = func() {}

// usageBuildReports advances the index once and answers every query from what it then holds.
func usageBuildReports(qs []usageQuery) ([]usageReport, error) {
	var reps []usageReport
	err := withUsageIndex(func(ix *usageIndex, rows []usageRow) ([]usageRow, error) {
		usageAdvanced()
		added, cov, notes := usageAdvance(ix, usageBudget)
		current := usageCurrent(ix, append(rows[:len(rows):len(rows)], added...))
		for _, q := range qs {
			reps = append(reps, usageReportFrom(q, ix, current, cov, notes))
		}
		return added, nil
	})
	return reps, err
}

func usageReportFrom(q usageQuery, ix *usageIndex, rows []usageRow, cov usageCoverage, notes map[string]string) usageReport {
	now := q.Now.In(usageLocal())
	today := now.Format("2006-01-02")
	since := now.AddDate(0, 0, -(q.Days - 1)).Format("2006-01-02")
	prices, ignored := usagePrices()
	rep := usageReport{By: q.By, Since: since, Until: today, UTCOffset: now.Format("-07:00"), Index: cov,
		Prices: usagePricesInfo{Label: usageCostLabel, Recorded: prices.recorded(), Entries: len(prices), Ignored: ignored}}

	byKey, byModel, byEngine := map[string]*usageLine{}, map[string]*usageLine{}, map[string]*usageTokens{}
	add := func(m map[string]*usageLine, key string, r usageRow) *usageLine {
		if m[key] == nil {
			m[key] = &usageLine{Key: key}
		}
		m[key].Tokens.add(r.usageTokens)
		m[key].usageCost.add(prices, r)
		return m[key]
	}
	if q.By == "day" {
		for d := 0; d < q.Days; d++ {
			day := now.AddDate(0, 0, -d).Format("2006-01-02")
			byKey[day] = &usageLine{Key: day}
		}
	}
	before := now.AddDate(0, 0, -(2*q.Days - 1)).Format("2006-01-02")
	tied, excluded := map[int]string{}, map[string]map[int]bool{}
	for _, s := range ix.Sources {
		if s.Tied != "" {
			tied[s.ID] = s.Tied
		}
	}
	for _, r := range rows {
		if r.Day < before || r.Day > today || !q.matches(r) {
			continue
		}
		if r.Day < since {
			if tied[r.Source] == "" {
				rep.Previous.add(r.usageTokens)
				rep.PreviousCost.add(prices, r)
			}
			continue
		}
		if why := tied[r.Source]; why != "" {
			if excluded[why] == nil {
				excluded[why] = map[int]bool{}
			}
			excluded[why][r.Source] = true
			continue
		}
		rep.Total.add(r.usageTokens)
		rep.TotalCost.add(prices, r)
		if r.Day == today {
			rep.Today.add(r.usageTokens)
			rep.TodayCost.add(prices, r)
		}
		if byEngine[r.Engine] == nil {
			byEngine[r.Engine] = &usageTokens{}
		}
		byEngine[r.Engine].add(r.usageTokens)
		add(byModel, usageModelName(r.Model), r)
		switch q.By {
		case "day":
			add(byKey, r.Day, r)
		case "model":
			add(byKey, usageModelName(r.Model), r)
		case "project":
			add(byKey, usageProjectOf(r.Folder), r)
		case "engine":
			add(byKey, r.Engine, r)
		case "account":
			add(byKey, usageAccountName(r.Home), r)
		case "kind":
			add(byKey, usageKindName(r.Kind), r)
		case "session":
			switch {
			case r.Loop != "":
				l := add(byKey, "loop "+r.Loop, r)
				l.Loop, l.Folder = r.Loop, r.Folder
			case r.Job != "":
				l := add(byKey, "job "+r.Job, r)
				l.Job, l.Folder = r.Job, r.Folder
			default:
				l := add(byKey, r.Engine+"\x00"+r.Session, r)
				l.Key, l.Engine = r.Session, r.Engine
				if r.Kind == "" || l.Folder == "" {
					l.Folder = r.Folder
				}
			}
		}
	}
	rep.Rows = usageSorted(byKey, q.By == "day")
	if q.Summary {
		rep.TopModels = usageSorted(byModel, false)
		rep.TopModels = rep.TopModels[:min(5, len(rep.TopModels))]
	}

	for why, files := range excluded {
		rep.Excluded = append(rep.Excluded, usageExcluded{Reason: "counted from the record of " + why, Files: len(files)})
	}
	sort.Slice(rep.Excluded, func(i, j int) bool { return rep.Excluded[i].Reason < rep.Excluded[j].Reason })

	indexed := map[string]bool{}
	for _, s := range ix.Sources {
		indexed[s.Engine] = true
	}
	for _, name := range engine.Names() {
		e := usageEngine{Engine: name, Status: usageNotReported}
		for _, reader := range usageReaders {
			if name != reader {
				continue
			}
			e.Status, e.Reason = usageNoHistory, notes[name]
			if indexed[name] {
				e.Status, e.Tokens = usageReported, &usageTokens{}
				if t := byEngine[name]; t != nil {
					e.Tokens = t
				}
				if e.Reason != "" {
					e.Reason = "not read this time, so figures are as of the last read: " + e.Reason
				}
			} else if e.Reason != "" {
				e.Status = usageUnread
			}
		}
		rep.Engines = append(rep.Engines, e)
	}
	return rep
}
