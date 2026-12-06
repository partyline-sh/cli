package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// loopFixture writes an invented loop: a builder, an arbiter and a decider run in usage.jsonl, a
// reviewer's review file, and the builder's contractor record in the given folder, which ran
// from 10:00 to 11:00 local on 2026-03-02.
func (f *usageFixture) loopFixture(id, worktree string) {
	f.t.Helper()
	at := func(clock string) string { return "2026-03-02T" + clock + ":00-07:00" }
	dir := filepath.Join(f.home, ".partyline", "loops", id)
	f.write(filepath.Join(dir, "run.json"), `{"id":"`+id+`","repo":"`+worktree+`","state":"pr_ready","Created":"`+at("09:55")+`"}`)
	f.write(filepath.Join(dir, "usage.jsonl"),
		`{"at":"`+at("10:30")+`","role":"builder","round":1,"build":1,"engine":"codex:acme/coder:high","tokens":{"In":1000,"Out":200,"Cached":3000,"CostUSD":0}}`+"\n",
		`{"at":"`+at("10:50")+`","role":"arbiter","round":1,"engine":"claude:acme/secure-large","tokens":{"In":40,"Out":4,"Cached":400,"CostUSD":0.25}}`+"\n",
		`{"at":"`+at("10:55")+`","role":"decider","round":1,"engine":"claude:acme/secure-large","tokens":{"In":50,"Out":5,"Cached":500,"CostUSD":0}}`+"\n")
	review := filepath.Join(dir, "review-r1-1-claude_acme_secure-small.json")
	f.write(review, `{"engine":"claude:acme/secure-small","verdict":"pass","findings":[],"tokens":{"In":60,"Out":6,"Cached":600,"CostUSD":0}}`)
	when, _ := time.Parse(time.RFC3339, at("10:40"))
	if err := os.Chtimes(review, when, when); err != nil {
		f.t.Fatal(err)
	}
	f.write(filepath.Join(f.home, ".partyline", "contractors", "c0ffee01.json"),
		`{"id":"c0ffee01","loop":"`+id+`","role":"builder","engine":"codex:acme/coder","dir":"`+worktree+`","started":"`+at("10:00")+`","ended":"`+at("11:00")+`","state":"done"}`)
}

func TestUsageByKindCountsEachRunOnce(t *testing.T) {
	kinds := func(f *usageFixture) map[string]usageTokens {
		out := map[string]usageTokens{}
		for _, l := range f.report("kind", 7).Rows {
			out[l.Key] = l.Tokens
		}
		return out
	}
	want := func(t *testing.T, got, want map[string]usageTokens) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s = %+v, want %+v", k, got[k], w)
			}
		}
	}

	t.Run("a loop's runs count once, and a person's work beside a builder is still theirs", func(t *testing.T) {
		f := newUsageFixture(t)
		// As loops really run: the builder contractor's folder is the repository root, 10:00 to 11:00
		// local, and the builder itself leaves no history file.
		f.loopFixture("a1b2c3", "/work/alpha")
		// A second contractor that never recorded an end: nothing after it may be dropped either.
		f.write(filepath.Join(f.home, ".partyline", "contractors", "c0ffee02.json"),
			`{"id":"c0ffee02","loop":"a1b2c3","role":"arbiter","engine":"claude:acme/secure-large","dir":"/work/alpha","started":"2026-03-02T10:45:00-07:00","state":"running"}`)
		// The person's own session in that repository, wholly inside the builder's hour, and a subagent of it.
		f.write(f.claudeFile("sess-person"),
			claudeUsageLine("2026-03-02T17:20:00Z", "req-p1", "acme/secure-large", "/work/alpha", 500, 0, 0, 50),
			claudeUsageLine("2026-03-02T17:40:00Z", "req-p2", "acme/secure-large", "/work/alpha", 20, 0, 0, 2))
		f.write(f.subagentFile("sess-person", "s1"),
			claudeUsageLine("2026-03-02T17:30:00Z", "req-s1", "acme/secure-small", "/work/alpha", 300, 0, 0, 30))
		// And one that started after the open-ended record.
		f.write(f.claudeFile("sess-later"),
			claudeUsageLine("2026-03-03T01:30:00Z", "req-l1", "acme/secure-large", "/work/alpha", 9, 0, 0, 9))
		for range 2 {
			want(t, kinds(f), map[string]usageTokens{
				"interactive":   {529, 0, 0, 61},
				"subagent":      {300, 0, 0, 30},
				"loop builder":  {1000, 0, 3000, 200}, // once, from the loop's record
				"loop reviewer": {60, 0, 600, 6},
				"arbiter":       {40, 0, 400, 4},
				"decider":       {50, 0, 500, 5},
			})
		}
		rep := f.report("kind", 7)
		if len(rep.Excluded) != 0 {
			t.Errorf("history files were left out on account of a loop: %+v", rep.Excluded)
		}
		if rep.Total != (usageTokens{1979, 0, 4500, 306}) {
			t.Errorf("total = %+v", rep.Total)
		}

		// The loop's row carries its id and repository, and a subagent rolls up to its parent session.
		var loop, parent usageLine
		for _, l := range f.report("session", 7).Rows {
			switch l.Key {
			case "loop a1b2c3":
				loop = l
			case "sess-person":
				parent = l
			}
		}
		if loop.Loop != "a1b2c3" || loop.Folder != "/work/alpha" || loop.Tokens != (usageTokens{1150, 0, 4500, 215}) {
			t.Errorf("loop row = %+v", loop)
		}
		if parent.Tokens != (usageTokens{820, 0, 0, 82}) {
			t.Errorf("sess-person with its subagent = %+v", parent.Tokens)
		}

		// The loop's record is deleted: its rows keep their totals and its id.
		if err := os.RemoveAll(filepath.Join(f.home, ".partyline", "loops", "a1b2c3")); err != nil {
			t.Fatal(err)
		}
		if got := kinds(f); got["loop builder"] != (usageTokens{1000, 0, 3000, 200}) || got["interactive"] != (usageTokens{529, 0, 0, 61}) {
			t.Errorf("after the loop record was deleted: %v", got)
		}
		found := false
		for _, l := range f.report("session", 7).Rows {
			found = found || l.Loop == "a1b2c3"
		}
		if !found {
			t.Error("the deleted loop's row lost its id")
		}
	})

	t.Run("a job run counts as a job, and only its own history file is left out", func(t *testing.T) {
		f := newUsageFixture(t)
		dir := filepath.Join(f.home, ".partyline", "jobs", "runs", "digest-0123456789ab", "run1")
		f.write(filepath.Join(dir, "run.json"), `{"id":"run1","job":"local:/work/gamma#digest","state":"succeeded","started":"2026-03-02T10:00:00-07:00","ended":"2026-03-02T10:20:00-07:00"}`)
		f.write(filepath.Join(dir, "activity-summary.json"), `{"commands":3,"tokens":{"input_tokens":800,"output_tokens":90}}`)
		f.write(filepath.Join(dir, "launch.json"), `{"engine":"codex","repo":"/work/gamma","worktree":"/work/job-tree/run1","args":["codex","exec","-m","acme/coder","-"]}`)
		// The run's own history file, in the run's worktree and inside its time.
		f.write(f.codexFile("2026-03-02T10-01-00-job1"),
			`{"timestamp":"2026-03-02T17:01:00Z","type":"session_meta","payload":{"id":"cdx-job","cwd":"/work/job-tree/run1"}}`+"\n",
			codexCountLine("2026-03-02T17:05:00Z", 800, 300, 90))
		// A person's session in the job's repository at the same time, and one in the run's worktree after the run.
		f.write(f.claudeFile("sess-repo"),
			claudeUsageLine("2026-03-02T17:05:00Z", "req-r1", "acme/secure-large", "/work/gamma", 11, 0, 0, 1))
		f.write(f.claudeFile("sess-after"),
			claudeUsageLine("2026-03-02T19:00:00Z", "req-a1", "acme/secure-large", "/work/job-tree/run1", 22, 0, 0, 2))
		want(t, kinds(f), map[string]usageTokens{"job": {800, 0, 0, 90}, "interactive": {33, 0, 0, 3}})
		rep := f.report("session", 7)
		if len(rep.Excluded) != 1 || rep.Excluded[0].Files != 1 || rep.Excluded[0].Reason != "counted from the record of job local:/work/gamma#digest run run1" {
			t.Errorf("excluded = %+v", rep.Excluded)
		}
		var job usageLine
		for _, l := range rep.Rows {
			if l.Job != "" {
				job = l
			}
			if l.Key == "cdx-job" {
				t.Errorf("the job's history file is a session row: %+v", l)
			}
		}
		if len(rep.Rows) != 3 || job.Job != "local:/work/gamma#digest" || job.Folder != "/work/gamma" {
			t.Errorf("rows = %+v", rep.Rows)
		}
		if models := f.rows("model"); models["acme/coder"] != (usageTokens{800, 0, 0, 90}) {
			t.Errorf("models = %v", models)
		}
	})

	t.Run("with no loops, jobs or opencode the earlier output is unchanged", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		q, _, _ := usageArgs(nil)
		q.Now = f.now
		rep, err := usageBuildReport(q)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(rep)
		const zero = `{"input":0,"cache_write":0,"cache_read":0,"output":0}`
		// No price is known for any model, so every row with tokens is unpriced: null, never zero.
		row := func(key string, in, cacheWrite, cacheRead, out int) string {
			tokens := fmt.Sprintf(`{"input":%d,"cache_write":%d,"cache_read":%d,"output":%d}`, in, cacheWrite, cacheRead, out)
			if tokens == zero {
				return `{"key":"` + key + `","tokens":` + zero + `,"cost":null}`
			}
			return `{"key":"` + key + `","tokens":` + tokens + `,"cost":null,"unpriced_tokens":` + tokens + `}`
		}
		unpriced := func(in, cacheWrite, cacheRead, out int) string {
			return fmt.Sprintf(`{"cost":null,"unpriced_tokens":{"input":%d,"cache_write":%d,"cache_read":%d,"output":%d}}`, in, cacheWrite, cacheRead, out)
		}
		wantJSON := `{"by":"day","since":"2026-02-25","until":"2026-03-03","utc_offset":"-07:00","today":` + zero +
			`,"total":{"input":1211,"cache_write":22,"cache_read":908,"output":151},"previous":` + zero +
			`,"today_cost":{"cost":null},"total_cost":` + unpriced(1211, 22, 908, 151) + `,"previous_cost":{"cost":null}` +
			`,"prices":{"label":"API-equivalent","recorded":"","entries":0},"rows":[` +
			row("2026-03-03", 0, 0, 0, 0) + `,` + row("2026-03-02", 1111, 2, 608, 101) + `,` + row("2026-03-01", 100, 20, 300, 50) + `,` +
			row("2026-02-28", 0, 0, 0, 0) + `,` + row("2026-02-27", 0, 0, 0, 0) + `,` + row("2026-02-26", 0, 0, 0, 0) + `,` +
			row("2026-02-25", 0, 0, 0, 0) + `],"top_models":[` +
			row("acme/coder", 600, 0, 400, 50) + `,` + row("acme/coder-mini", 500, 0, 200, 40) + `,` +
			row("acme/secure-large", 100, 20, 300, 50) + `,` + row("acme/secure-small", 11, 2, 8, 11) + `],"engines":[` +
			`{"engine":"claude","status":"reported","tokens":{"input":111,"cache_write":22,"cache_read":308,"output":61}},` +
			`{"engine":"codex","status":"reported","tokens":{"input":1100,"cache_write":0,"cache_read":600,"output":90}},` +
			`{"engine":"gemini","status":"not reported yet"},{"engine":"opencode","status":"not reported","reason":"no store found"},` +
			`{"engine":"goose","status":"not reported yet"},{"engine":"antigravity","status":"not reported yet"},` +
			`{"engine":"llm","status":"not reported yet"},{"engine":"prime-agent","status":"not reported yet"}],` +
			`"index":{"state":"complete","files":3,"files_indexed":3,"bytes":` + bytesOf(t, f) + `,"bytes_indexed":` + bytesOf(t, f) + `,"skipped_lines":0}}`
		if string(got) != wantJSON {
			t.Errorf("default --json:\n got %s\nwant %s", got, wantJSON)
		}
	})
}

// bytesOf is the size of the seeded history files, as the index reports it.
func bytesOf(t *testing.T, f *usageFixture) string {
	t.Helper()
	var n int64
	for _, p := range []string{f.claudeFile("sess-a"), f.subagentFile("sess-a", "x1"), f.codexFile("2026-03-02T10-00-00-cdx1")} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		n += info.Size()
	}
	b, _ := json.Marshal(n)
	return string(b)
}
