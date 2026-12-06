package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestUsageIndexReadsClaudeAndCodex(t *testing.T) {
	wantRows := func(t *testing.T, got, want map[string]usageTokens) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s = %+v, want %+v", k, got[k], w)
			}
		}
	}

	t.Run("totals by day, model and session, each class apart", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		wantRows(t, f.rows("model"), map[string]usageTokens{
			"acme/secure-large": {100, 20, 300, 50}, // the request written on two lines counts once
			"acme/secure-small": {11, 2, 8, 11},
			"acme/coder":        {600, 0, 400, 50},
			"acme/coder-mini":   {500, 0, 200, 40}, // 300, 0, 200, 30 between readings, then the new count whole
		})
		wantRows(t, f.rows("session"), map[string]usageTokens{
			"sess-a": {111, 22, 308, 61}, // its subagent's tokens included
			"cdx-1":  {1100, 0, 600, 90},
		})
		wantRows(t, f.rows("project"), map[string]usageTokens{
			"/work/alpha": {111, 22, 308, 61}, // a folder that no longer exists is its own project
			"/work/beta":  {1100, 0, 600, 90},
		})
		wantRows(t, f.rows("day"), map[string]usageTokens{
			"2026-03-03": {}, "2026-03-02": {1111, 2, 608, 101}, "2026-03-01": {100, 20, 300, 50},
			"2026-02-28": {}, "2026-02-27": {}, "2026-02-26": {}, "2026-02-25": {},
		})
		rep := f.report("day", 7)
		if rep.Total != (usageTokens{1211, 22, 908, 151}) || rep.Today != (usageTokens{}) {
			t.Errorf("total = %+v, today = %+v", rep.Total, rep.Today)
		}
		if rep.Since != "2026-02-25" || rep.Until != "2026-03-03" || rep.UTCOffset != "-07:00" || rep.Index.State != "complete" {
			t.Errorf("range = %s..%s %s, index %+v", rep.Since, rep.Until, rep.UTCOffset, rep.Index)
		}
		if one := f.report("day", 2); one.Total != (usageTokens{1111, 2, 608, 101}) {
			t.Errorf("--since 2d total = %+v", one.Total)
		}
	})

	t.Run("an append is read from the stored offset", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		f.report("day", 7)
		path := f.claudeFile("sess-a")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		starts := map[string]int64{}
		usageReadFrom = func(p string, offset int64) { starts[p] = offset }
		f.append(path, claudeUsageLine("2026-03-03T17:00:00Z", "req-3", "acme/secure-large", "/work/alpha", 5, 0, 0, 6))
		// The last request of the earlier read, written once more, still counts once.
		f.append(path, claudeUsageLine("2026-03-02T18:00:02Z", "req-2", "acme/secure-small", "/work/alpha", 10, 0, 5, 9))
		rep := f.report("day", 7)
		if len(starts) != 1 || starts[path] != info.Size() {
			t.Errorf("reads started at %v, want only %s at %d", starts, path, info.Size())
		}
		if rep.Total != (usageTokens{1216, 22, 908, 159}) || rep.Today != (usageTokens{5, 0, 0, 6}) {
			t.Errorf("total = %+v, today = %+v", rep.Total, rep.Today)
		}
		starts = map[string]int64{}
		if again := f.report("day", 7); len(starts) != 0 || again.Total != rep.Total {
			t.Errorf("an unchanged machine was read again: %v, total %+v", starts, again.Total)
		}
	})

	t.Run("a half-written last line waits until it is complete", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		line := claudeUsageLine("2026-03-03T17:00:00Z", "req-4", "acme/secure-large", "/work/alpha", 7, 0, 0, 8)
		f.append(f.claudeFile("sess-a"), line[:len(line)/2])
		if rep := f.report("day", 7); rep.Today != (usageTokens{}) || rep.Index.State != "complete" {
			t.Errorf("half a line was counted: today %+v, index %+v", rep.Today, rep.Index)
		}
		f.append(f.claudeFile("sess-a"), line[len(line)/2:])
		if rep := f.report("day", 7); rep.Today != (usageTokens{7, 0, 0, 8}) {
			t.Errorf("today = %+v after the line was completed", rep.Today)
		}
	})

	t.Run("a truncated file and a replaced file are re-read, not doubled", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		f.report("day", 7)
		// The Codex file is cut back, in place, to its first reading.
		f.write(f.codexFile("2026-03-02T10-00-00-cdx1"),
			`{"timestamp":"2026-03-02T17:00:00Z","type":"session_meta","payload":{"id":"cdx-1","cwd":"/work/beta"}}`+"\n",
			codexModelLine("2026-03-02T17:00:01Z", "acme/coder", "/work/beta"),
			codexCountLine("2026-03-02T17:01:00Z", 1000, 400, 50))
		// The Claude file is replaced by another, longer file under the same name.
		next := f.claudeFile("sess-a") + ".next"
		f.write(next,
			claudeUsageLine("2026-03-02T18:00:00Z", "req-5", "acme/secure-small", "/work/alpha", 2, 0, 0, 3),
			claudeUsageLine("2026-03-02T18:00:05Z", "req-6", "acme/secure-small", "/work/alpha", 20, 0, 0, 30),
			claudeUsageLine("2026-03-02T18:00:06Z", "req-7", "acme/secure-small", "/work/alpha", 200, 0, 0, 300),
			claudeUsageLine("2026-03-02T18:00:07Z", "req-8", "acme/secure-small", "/work/alpha", 2000, 0, 0, 3000),
			claudeUsageLine("2026-03-02T18:00:08Z", "req-10", "acme/secure-small", "/work/alpha", 20000, 0, 0, 30000),
			claudeUsageLine("2026-03-02T18:00:09Z", "req-11", "acme/secure-small", "/work/alpha", 200000, 0, 0, 300000))
		if err := os.Rename(next, f.claudeFile("sess-a")); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			wantRows(t, f.rows("session"), map[string]usageTokens{
				"sess-a": {222223, 2, 3, 333337}, // the new file, and the subagent file that did not change
				"cdx-1":  {600, 0, 400, 50},
			})
		}
	})

	t.Run("a line over the cap is skipped and reported", func(t *testing.T) {
		f := newUsageFixture(t)
		usageLineCap = 600
		long := claudeUsageLine("2026-03-03T17:00:00Z", "req-long", "acme/secure-large", strings.Repeat("/padding", 200), 900, 0, 0, 900)
		f.write(f.claudeFile("sess-b"), long,
			claudeUsageLine("2026-03-03T17:00:01Z", "req-12", "acme/secure-large", "/work/alpha", 3, 0, 0, 4))
		rep := f.report("day", 7)
		if rep.Today != (usageTokens{3, 0, 0, 4}) || rep.Index.SkippedLines != 1 || rep.Index.State != "complete" {
			t.Errorf("today = %+v, index = %+v", rep.Today, rep.Index)
		}
		out, _ := json.Marshal(f.report("day", 7))
		if !strings.Contains(string(out), `"skipped_lines":1`) {
			t.Errorf("--json does not report the skipped line: %s", out)
		}
	})

	t.Run("out of time says still indexing with what is covered", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		usageBudget = 0
		rep := f.report("day", 7)
		if rep.Index.State != "still indexing" || rep.Index.FilesIndexed != 0 || rep.Index.Files != 3 || rep.Total != (usageTokens{}) {
			t.Errorf("index = %+v, total = %+v", rep.Index, rep.Total)
		}
		var text strings.Builder
		usagePrint(&text, rep)
		if !strings.Contains(text.String(), "still indexing: 0 of 3 history files") {
			t.Errorf("text does not say still indexing:\n%s", text.String())
		}
	})

	t.Run("an empty machine: no engine is zero, and the JSON is stable", func(t *testing.T) {
		f := newUsageFixture(t)
		q, mode, err := usageArgs([]string{"--json"})
		if err != nil || !mode.json {
			t.Fatal(err, mode)
		}
		q.Now = f.now
		rep, err := usageBuildReport(q)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(rep)
		const zero = `{"input":0,"cache_write":0,"cache_read":0,"output":0}`
		want := `{"by":"day","since":"2026-02-25","until":"2026-03-03","utc_offset":"-07:00","today":` + zero + `,"total":` + zero + `,"previous":` + zero + `,"today_cost":{"cost":null},"total_cost":{"cost":null},"previous_cost":{"cost":null},"prices":{"label":"API-equivalent","recorded":"","entries":0}` + `,"rows":[` +
			`{"key":"2026-03-03","tokens":` + zero + `,"cost":null},{"key":"2026-03-02","tokens":` + zero + `,"cost":null},{"key":"2026-03-01","tokens":` + zero + `,"cost":null},` +
			`{"key":"2026-02-28","tokens":` + zero + `,"cost":null},{"key":"2026-02-27","tokens":` + zero + `,"cost":null},{"key":"2026-02-26","tokens":` + zero + `,"cost":null},` +
			`{"key":"2026-02-25","tokens":` + zero + `,"cost":null}],"engines":[` +
			`{"engine":"claude","status":"no history found"},{"engine":"codex","status":"no history found"},` +
			`{"engine":"gemini","status":"not reported yet"},{"engine":"opencode","status":"not reported","reason":"no store found"},` +
			`{"engine":"goose","status":"not reported yet"},{"engine":"antigravity","status":"not reported yet"},` +
			`{"engine":"llm","status":"not reported yet"},{"engine":"prime-agent","status":"not reported yet"}],` +
			`"index":{"state":"complete","files":0,"files_indexed":0,"bytes":0,"bytes_indexed":0,"skipped_lines":0}}`
		if string(got) != want {
			t.Errorf("--json on an empty machine:\n got %s\nwant %s", got, want)
		}
		var text strings.Builder
		usagePrint(&text, rep)
		for _, line := range []string{"claude       no history found", "opencode     not reported (no store found)", "gemini       not reported yet"} {
			if !strings.Contains(text.String(), line) {
				t.Errorf("text lacks %q:\n%s", line, text.String())
			}
		}
	})

	t.Run("arguments", func(t *testing.T) {
		if q, _, err := usageArgs([]string{"--since", "30d", "--by=model"}); err != nil || q.Days != 30 || q.By != "model" || q.Summary {
			t.Errorf("q = %+v, err = %v", q, err)
		}
		if q, mode, err := usageArgs([]string{"--kind", "loop builder", "--engine=codex", "--web", "--no-open"}); err != nil || q.Kind != "loop builder" || q.Engine != "codex" || !mode.web || !mode.noOpen {
			t.Errorf("q = %+v, mode = %+v, err = %v", q, mode, err)
		}
		for _, bad := range [][]string{{"--since", "30"}, {"--since", "0d"}, {"--by", "colour"}, {"--by"}, {"extra"}, {"--no-open"}, {"--colour", "red"}} {
			if _, _, err := usageArgs(bad); err == nil {
				t.Errorf("%v was accepted", bad)
			}
		}
	})
}
