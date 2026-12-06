package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestUsageWebAPIMatchesTheCommand(t *testing.T) {
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/loop-tree")
	w := newWebFixture(t)
	cookie := w.open()
	for _, c := range []struct {
		args  []string
		query string
	}{
		{nil, ""},
		{[]string{"--by", "model"}, "by=model"},
		{[]string{"--by", "session", "--since", "2d"}, "by=session&since=2d"},
		{[]string{"--by", "kind", "--engine", "claude"}, "by=kind&engine=claude"},
		{[]string{"--by", "day", "--kind", "loop builder"}, "by=day&kind=loop+builder"},
		{[]string{"--by", "project", "--model", "acme/coder"}, "by=project&model=acme%2Fcoder"},
		{[]string{"--by", "engine", "--project", "/work/alpha"}, "by=engine&project=%2Fwork%2Falpha"},
		{[]string{"--by", "account", "--account", f.home}, "by=account&account=" + url.QueryEscape(f.home)},
		{[]string{"--by", "model", "--kind", "subagent", "--since", "30d"}, "by=model&kind=subagent&since=30d"},
	} {
		q, _, err := usageArgs(append([]string{"--json"}, c.args...))
		if err != nil {
			t.Fatal(err)
		}
		q.Now = usageNow()
		rep, err := usageBuildReport(q)
		if err != nil {
			t.Fatal(err)
		}
		var command bytes.Buffer
		enc := json.NewEncoder(&command)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		res, body := w.do(webAsk{path: "/api/usage?" + c.query, cookie: cookie})
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
			t.Fatalf("%s: %d %q", c.query, res.StatusCode, body)
		}
		var fromCommand, fromAPI map[string]any
		if json.Unmarshal(command.Bytes(), &fromCommand) != nil || json.Unmarshal([]byte(body), &fromAPI) != nil {
			t.Fatalf("%s: not JSON", c.query)
		}
		if !reflect.DeepEqual(fromCommand, fromAPI) {
			t.Errorf("%s: the API and the command differ:\n api %s\n cmd %s", c.query, body, command.String())
		}
		if rows, _ := fromAPI["rows"].([]any); len(rows) == 0 {
			t.Errorf("%s: no rows to compare", c.query)
		}
	}
}

// The page asks once per refresh, the history is read once for it, and each view it gets is the
// command's report for that view and those filters.
func TestUsageWebPageIsOneRequest(t *testing.T) {
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/alpha")
	w := newWebFixture(t)
	cookie := w.open()
	advances := 0
	prev := usageAdvanced
	t.Cleanup(func() { usageAdvanced = prev })
	usageAdvanced = func() { advances++ }
	res, body := w.do(webAsk{path: "/api/page?since=30d&engine=claude", cookie: cookie})
	if res.StatusCode != http.StatusOK || advances != 1 {
		t.Fatalf("%d, the history was read %d times for one refresh: %q", res.StatusCode, advances, body)
	}
	var data struct {
		Reports map[string]json.RawMessage `json:"reports"`
		Options map[string][]string        `json:"options"`
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil || len(data.Reports) != 5 {
		t.Fatalf("%v: %q", err, body)
	}
	for by, got := range data.Reports {
		q, _, err := usageArgs([]string{"--json", "--since", "30d", "--engine", "claude", "--by", by})
		if err != nil {
			t.Fatal(err)
		}
		q.Now = usageNow()
		rep, err := usageBuildReport(q)
		if err != nil {
			t.Fatal(err)
		}
		command, _ := json.Marshal(rep)
		var a, b any
		if json.Unmarshal(command, &a) != nil || json.Unmarshal(got, &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("view %s differs from `ptln usage --json --by %s`:\n page %s\n cmd  %s", by, by, got, command)
		}
	}
	// The filters' lists are every value in the range, not only what the current filter leaves.
	if !reflect.DeepEqual(data.Options["engine"], []string{"codex", "claude"}) || len(data.Options["kind"]) != 6 || len(data.Options["account"]) != 2 {
		t.Errorf("options = %v", data.Options)
	}
	if res, _ := w.do(webAsk{path: "/api/page?by=day", cookie: cookie}); res.StatusCode != http.StatusBadRequest {
		t.Errorf("by on the page request: %d", res.StatusCode)
	}
	script, _ := localPageFiles.ReadFile("localpage/page.js")
	if strings.Count(string(script), `"/api/page?"`) != 1 || strings.Contains(string(script), "/api/usage") || strings.Contains(string(script), "Promise.all") {
		t.Error("the page's script does not load a refresh with the one /api/page request")
	}
}
