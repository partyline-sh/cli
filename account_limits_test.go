package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uitheme "partyline.sh/partyline/internal/theme"
)

func TestAccountLimitsCodex(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "05")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	weekly := fmt.Sprintf(`{"used_percent":48,"window_minutes":10080,"resets_at":%d}`, at.Add(24*time.Hour).Unix())
	event := func(at time.Time, id, primary, secondary string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":%q,"primary":%s,"secondary":%s}}}`, at.Format(time.RFC3339), id, primary, secondary)
	}
	for i, line := range []string{event(at.Add(-time.Hour), "codex", "null", weekly), event(at, "codex", weekly, `{"used_percent":0,"window_minutes":300}`) + "\n" + event(at.Add(time.Minute), "another", weekly, "null")} {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("rollout-%d.jsonl", i)), []byte(line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	q := readCodexQuota(root)
	week, wok := quotaRemaining(q.Week, at)
	five, fok := quotaRemaining(q.Five, at)
	if !q.At.Equal(at) || !wok || !fok || week != 52 || five != 100 {
		t.Fatal(q)
	}
	if _, ok := quotaRemaining(q.Week, at.Add(48*time.Hour)); ok {
		t.Fatal("stale weekly limit displayed")
	}
}
func TestAccountLimitsClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile := filepath.Join(home, ".claude")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	existing := `{"statusLine":{"type":"command","command":"cat","padding":2}}`
	if err := os.WriteFile(filepath.Join(profile, "settings.json"), []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	argv := withClaudeQuota(Spec{Dir: home, AccountHome: profile}, []string{"claude", "--settings", sessionSettings(nil)})
	var cfg struct {
		Line struct {
			Command string
			Padding int
		} `json:"statusLine"`
		Hooks map[string]any
	}
	if err := json.Unmarshal([]byte(argv[len(argv)-1]), &cfg); err != nil || !strings.Contains(cfg.Line.Command, "limits-statusline render") || cfg.Line.Padding != 2 || cfg.Hooks["Stop"] == nil {
		t.Fatal(cfg, err)
	}
	input := `{"session_id":"private-marker","rate_limits":{"seven_day":{"used_percentage":81,"resets_at":2000000000}}}`
	var output bytes.Buffer
	collectClaudeQuota(strings.NewReader(input), &output, profile)
	snapshot, err := os.ReadFile(quotaCache(profile))
	if err != nil || output.String() != input || bytes.Contains(snapshot, []byte("private-marker")) {
		t.Fatal(err)
	}
	readings := readMenuQuota([]limitAccount{{"claude", profile}})
	q := readings[0].Quota
	if q.At.IsZero() || q.Five != nil || q.Week == nil || *q.Week.Used != 81 {
		t.Fatal(q)
	}
	if err := os.WriteFile(filepath.Join(profile, "settings.local.json"), []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}
	if got := withClaudeQuota(Spec{Dir: home, AccountHome: profile}, []string{"claude"}); len(got) != 1 {
		t.Fatal("overrode local renderer", got)
	}
}
func TestAccountLimitsMenu(t *testing.T) {
	m, _ := testMenu(t, "%1")
	m.items[0].engine = "codex"
	m.items[1].engine = "codex"
	if len(menuAccounts(m.items)) != 1 {
		t.Fatal("duplicate account")
	}
	m.items[1].accountHome = t.TempDir()
	accounts := menuAccounts(m.items)
	if len(accounts) != 2 {
		t.Fatal(accounts)
	}
	m.limits = readMenuQuota(accounts)
	m.w = 60
	view := stripANSI(m.View().Content)
	if !strings.Contains(view, "week left") || !strings.Contains(view, "no reading yet") || strings.Index(view, "LIMITS") > strings.Index(view, "OPEN TABS") {
		t.Fatal(view)
	}
}

// A plan with a weekly limit and no 5-hour window says so; an account never read says what starts it.
func TestLimitRowSaysWhatIsMissing(t *testing.T) {
	st := gateStyle{uitheme.All()[0]}
	now := time.Unix(1_900_000_000, 0)
	used := 40.0
	week := &quotaWindow{Used: &used, Reset: now.Add(48 * time.Hour).Unix()}
	weekOnly := stripANSI(accountReading{"Claude", quotaSnapshot{At: now, Week: week}}.line(st, now, 8, 2))
	if !strings.Contains(weekOnly, "60%") || !strings.Contains(weekOnly, "no 5-hour limit") || strings.Contains(weekOnly, "waiting") {
		t.Errorf("week only: %q", weekOnly)
	}
	never := stripANSI(accountReading{"Claude", quotaSnapshot{}}.line(st, now, 8, 2))
	if !strings.Contains(never, "no reading yet") || strings.Contains(never, "waiting") {
		t.Errorf("never read: %q", never)
	}
	stale := stripANSI(accountReading{"Claude", quotaSnapshot{At: now.Add(-time.Hour), Week: &quotaWindow{Used: &used, Reset: now.Add(-time.Minute).Unix()}}}.line(st, now, 8, 2))
	if !strings.Contains(stale, "waiting for a reading") {
		t.Errorf("a reading whose window has reset: %q", stale)
	}
}
