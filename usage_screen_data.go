package main

import "fmt"

// What the Usage screen shows, read through the report functions of `ptln usage`.

type usageScreenData struct {
	day, project, session, engine usageReport
	// hist is a day per row over usageScreenHistoryDays, for the bars: the other reports are the
	// last seven days.
	hist usageReport
	// open are the sessions open in Partyline now, by usageOpenKey: the ones ⏎ can switch to.
	open map[string]bool
	// complete says the index holds all the history there is; false while it is still being read.
	complete bool
}

func usageOpenKey(engine, session string) string { return engine + "\x00" + session }

// isOpen reports whether a session row is a session open in Partyline.
func (d usageScreenData) isOpen(row usageLine) bool {
	return row.Loop == "" && row.Job == "" && (d.open[usageOpenKey(row.Engine, row.Key)] || d.open[usageOpenKey("", row.Key)])
}

// usageScreenHistoryDays is how far back the bars go: eight weeks, the most the screen draws.
const usageScreenHistoryDays = 56

// usageScreenQueries are the reports the screen draws: the days with the top models, the
// projects, the sessions and the engines, each over the last seven days, and the days over
// usageScreenHistoryDays. All five are answered from one pass of the index.
func usageScreenQueries() []usageQuery {
	day := newUsageQuery()
	project, session, engine, hist := day, day, day, day
	_ = project.set("by", "project")
	_ = session.set("by", "session")
	_ = engine.set("by", "engine")
	_ = hist.set("by", "day")
	_ = hist.set("since", fmt.Sprintf("%dd", usageScreenHistoryDays))
	now := usageNow()
	day.Now, project.Now, session.Now, engine.Now, hist.Now = now, now, now, now, now
	return []usageQuery{day, project, session, engine, hist}
}

// usageReportsIndexed answers from what the index already holds. No history is read and nothing
// is written.
func usageReportsIndexed(qs []usageQuery) ([]usageReport, error) {
	var reps []usageReport
	err := withUsageIndex(func(ix *usageIndex, rows []usageRow) ([]usageRow, error) {
		for _, q := range qs {
			reps = append(reps, usageReportFrom(q, ix, rows, usageCoverage{}, nil))
		}
		return nil, nil
	})
	return reps, err
}

// usageScreenOpen lists the sessions open in Partyline; a variable so a test names its own.
var usageScreenOpen = func() map[string]bool {
	open := map[string]bool{}
	for _, it := range tmuxMenuItems() {
		if it.paneID == "" || len(it.run) > 0 {
			continue
		}
		for _, id := range []string{it.nativeID, it.sessKey} {
			if id != "" {
				open[usageOpenKey(it.engine, id)] = true
			}
		}
	}
	return open
}

// usageScreenReadIndex is one reading for the screen: what the index holds, or, with advance, what
// it holds after reading what is new in the history for at most usageBudget.
func usageScreenReadIndex(advance bool) (usageScreenData, error) {
	build := usageReportsIndexed
	if advance {
		build = usageBuildReports
	}
	reps, err := build(usageScreenQueries())
	if err != nil {
		return usageScreenData{}, err
	}
	return usageScreenData{day: reps[0], project: reps[1], session: reps[2], engine: reps[3], hist: reps[4], open: usageScreenOpen(),
		complete: advance && reps[0].Index.State == "complete"}, nil
}
