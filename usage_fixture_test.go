package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Invented history files for the usage tests: no line, path or id here comes from a real one.

type usageFixture struct {
	t    *testing.T
	home string
	now  time.Time
}

// newUsageFixture is an empty machine whose days are cut at UTC-07:00, at noon on 2026-03-03.
func newUsageFixture(t *testing.T) *usageFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	zone := time.FixedZone("fixture", -7*3600)
	prevZone, prevBudget, prevCap, prevFrom, prevNow := usageLocal, usageBudget, usageLineCap, usageReadFrom, usageNow
	now := time.Date(2026, 3, 3, 12, 0, 0, 0, zone)
	usageLocal = func() *time.Location { return zone }
	usageNow = func() time.Time { return now }
	usageBudget = time.Minute
	t.Cleanup(func() {
		usageLocal, usageBudget, usageLineCap, usageReadFrom, usageNow = prevZone, prevBudget, prevCap, prevFrom, prevNow
	})
	return &usageFixture{t: t, home: home, now: now}
}

func (f *usageFixture) claudeFile(session string) string {
	return filepath.Join(f.home, ".claude", "projects", "-work-alpha", session+".jsonl")
}

func (f *usageFixture) subagentFile(session, agent string) string {
	return filepath.Join(f.home, ".claude", "projects", "-work-alpha", session, "subagents", "agent-"+agent+".jsonl")
}

func (f *usageFixture) codexFile(name string) string {
	return filepath.Join(f.home, ".codex", "sessions", "2026", "03", "02", "rollout-"+name+".jsonl")
}

func (f *usageFixture) write(path string, lines ...string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *usageFixture) append(path, text string) {
	f.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		f.t.Fatal(err)
	}
}

func (f *usageFixture) report(by string, days int) usageReport {
	f.t.Helper()
	rep, err := usageBuildReport(usageQuery{Days: days, By: by, Now: f.now})
	if err != nil {
		f.t.Fatal(err)
	}
	return rep
}

func (f *usageFixture) rows(by string) map[string]usageTokens {
	out := map[string]usageTokens{}
	for _, l := range f.report(by, 7).Rows {
		out[l.Key] = l.Tokens
	}
	return out
}

func claudeUsageLine(stamp, request, model, cwd string, in, cacheWrite, cacheRead, out int) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"sessionId":"sess-a","cwd":%q,"requestId":%q,"uuid":"u-%s-%d","isSidechain":false,"message":{"id":"m-%s","model":%q,"usage":{"input_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":%d}}}`+"\n",
		stamp, cwd, request, request, out, request, model, in, cacheWrite, cacheRead, out)
}

func codexCountLine(stamp string, in, cached, out int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":0,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d},"last_token_usage":{}}}}`+"\n",
		stamp, in, cached, out, in+out)
}

func codexModelLine(stamp, model, cwd string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"cwd":%q,"model":%q}}`+"\n", stamp, cwd, model)
}

// seed writes one Claude session with a subagent and one Codex session. Totals, by hand:
//
//	acme/secure-large  100 input, 20 cache write, 300 cache read, 50 output  (local 2026-03-01)
//	acme/secure-small  11, 2, 8, 11                                           (2026-03-02; 1, 2, 3, 4 of it a subagent's)
//	acme/coder         600, 0, 400, 50                                        (2026-03-02)
//	acme/coder-mini    500, 0, 200, 40                                        (2026-03-02)
func (f *usageFixture) seed() {
	f.write(f.claudeFile("sess-a"),
		`{"type":"user","timestamp":"2026-03-02T06:29:00Z","cwd":"/work/alpha","message":{"role":"user","content":"an invented question about usage"}}`+"\n",
		// One request on two lines: the last line is the one counted. 06:30Z is 23:30 the day before, locally.
		claudeUsageLine("2026-03-02T06:30:00Z", "req-1", "acme/secure-large", "/work/alpha", 100, 20, 300, 40),
		claudeUsageLine("2026-03-02T06:30:01Z", "req-1", "acme/secure-large", "/work/alpha", 100, 20, 300, 50),
		"not json at all\n",
		claudeUsageLine("2026-03-02T18:00:00Z", "req-2", "acme/secure-small", "/work/alpha", 10, 0, 5, 7),
	)
	f.write(f.subagentFile("sess-a", "x1"),
		claudeUsageLine("2026-03-02T18:05:00Z", "req-9", "acme/secure-small", "/work/alpha", 1, 2, 3, 4))
	f.write(f.codexFile("2026-03-02T10-00-00-cdx1"),
		`{"timestamp":"2026-03-02T17:00:00Z","type":"session_meta","payload":{"id":"cdx-1","cwd":"/work/beta"}}`+"\n",
		codexModelLine("2026-03-02T17:00:01Z", "acme/coder", "/work/beta"),
		codexCountLine("2026-03-02T17:01:00Z", 1000, 400, 50),
		codexCountLine("2026-03-02T17:01:01Z", 1000, 400, 50), // the same reading again adds nothing
		codexModelLine("2026-03-02T17:02:00Z", "acme/coder-mini", "/work/beta"),
		codexCountLine("2026-03-02T17:03:00Z", 1500, 600, 80),
		codexCountLine("2026-03-02T17:04:00Z", 200, 0, 10), // lower than before: a new count, taken whole
	)
}
