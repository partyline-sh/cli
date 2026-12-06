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
