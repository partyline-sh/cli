package main

import "time"

// contactUsage is the Usage screen over invented figures: nothing is read from an index.
func contactUsage(render contactRender, now time.Time) {
	line := func(key string, in, write, read, out int64) usageLine {
		return usageLine{Key: key, Tokens: usageTokens{Input: in, CacheWrite: write, CacheRead: read, Output: out}}
	}
	day := usageReport{Today: usageTokens{Input: 41_000, CacheWrite: 12_000, CacheRead: 2_300_000, Output: 9_000},
		Total: usageTokens{Input: 310_000, CacheWrite: 96_000, CacheRead: 18_400_000, Output: 71_000}}
	for d, in := range []int64{41_000, 88_000, 0, 23_000, 67_000, 52_000, 39_000} {
		day.Rows = append(day.Rows, line(now.AddDate(0, 0, -d).Format("2006-01-02"), in, in/4, in*50, in/5))
	}
	day.TopModels = []usageLine{line("acme/secure-large", 210_000, 70_000, 12_000_000, 48_000), line("acme/coder", 100_000, 26_000, 6_400_000, 23_000)}
	project := usageReport{Rows: []usageLine{line("/workspace/alpha", 190_000, 60_000, 11_000_000, 44_000), line("/workspace/beta", 120_000, 36_000, 7_400_000, 27_000)}}
	export := line("3f2a9c1e", 150_000, 40_000, 9_000_000, 30_000)
	export.Engine, export.Folder = "claude", "/workspace/alpha"
	loop := line("loop a1b2c3", 90_000, 0, 5_000_000, 20_000)
	loop.Loop, loop.Folder = "a1b2c3", "/workspace/beta"
	m := newUsageScreenModel(usageScreenActions{now: func() time.Time { return now }})
	m.data = usageScreenData{day: day, project: project, session: usageReport{Rows: []usageLine{export, loop}},
		open: map[string]bool{usageOpenKey("claude", "3f2a9c1e"): true}, complete: true}
	m.loaded = true
	render("Usage / totals", m)
	m.data, m.indexing = usageScreenData{}, true
	render("Usage / empty, indexing", m)
}
