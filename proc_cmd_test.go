package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
	"time"
)

var updatePS = flag.Bool("update-ps", false, "rewrite testdata/ps-*.golden from the current output")

// psFixture is a machine with two open sessions, one closed one and a few orphans.
func psFixture(t *testing.T) *fakeMachine {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{
		101: "/work/docs", 102: "/work/docs", 201: "/work/docs/site", 301: "/work/api", 302: "/work/api",
		401: "/tmp/old", 402: "/work/shared", 403: "/work/other",
	}}
	f.add(100, 50, 0, "claude")
	f.add(101, 100, time.Minute, "node server.js --port 3000")
	f.add(102, 101, 2*time.Minute, "node --test test/")
	f.add(201, 1, 5*time.Minute, "npm run dev")
	f.add(300, 50, 0, "codex")
	f.add(301, 300, time.Minute, "python3 -m http.server 8000")
	f.add(302, 300, time.Minute, "redis-server *:6379")
	f.add(401, 1, -86*24*time.Hour, "redis-server *:6380")
	f.add(402, 1, -3*time.Hour, "node watch.js")
	f.add(403, 1, -17*24*time.Hour, "next dev")
	f.listen = "p101\nf3\nn*:3000\np201\nf3\nn*:5173\np301\nf3\nn*:8000\np302\nf3\nn*:6379\np401\nf3\nn127.0.0.1:6380\n"
	f.install(t)
	return f
}

func psGolden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/" + name
	if *updatePS {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update-ps to write it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n--- got\n%s--- want\n%s", name, got, want)
	}
}

func psOut(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := psRun(args, &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func psAt(t *testing.T, at time.Time) {
	t.Helper()
	was := psNow
	t.Cleanup(func() { psNow = was })
	psNow = func() time.Time { return at }
}

func TestPsGoldens(t *testing.T) {
	f := psFixture(t)
	panes := fakePanes(t, docsPane(), procPane{ID: "%2", Session: "sess-api", Name: "api", Tab: "api", Dir: "/work/api", PID: 300})
	// The docs session's first scan, then the api session closes.
	if _, err := procScanNow(procBase.Add(10 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	psAt(t, procBase.Add(10*time.Minute))
	psGolden(t, "ps-open.golden", psOut(t))
	*panes = (*panes)[:1]
	f.drop(300)
	f.set(301, 1)
	f.set(302, 1)
	if _, err := procScanNow(procBase.Add(time.Hour)); err != nil { // the watcher sees it close
		t.Fatal(err)
	}
	psAt(t, procBase.Add(3*time.Hour))
	psGolden(t, "ps-left.golden", psOut(t, "--left"))
}

func TestPsLeftShowsTenThenAll(t *testing.T) {
	f := psFixture(t)
	for pid := 500; pid < 515; pid++ {
		f.add(pid, 1, -time.Duration(pid)*time.Minute, "sleep 1000")
	}
	fakePanes(t, docsPane())
	psAt(t, procBase.Add(time.Hour))
	if got := psOut(t, "--left"); !contains(got, "… and 8 more: ptln ps --left --all") {
		t.Fatalf("not cut at 10:\n%s", got)
	}
	if got := psOut(t, "--left", "--all"); contains(got, "more: ptln ps") || !contains(got, "Started before tracking: 18") {
		t.Fatalf("--all:\n%s", got)
	}
}

func TestPsJSONRoundTrips(t *testing.T) {
	psFixture(t)
	fakePanes(t, docsPane())
	for _, args := range [][]string{{"--json"}, {"--left", "--json"}} {
		raw := psOut(t, args...)
		var got map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, raw)
		}
		for key, b := range got {
			var back any
			if key == "before" {
				var list []procEntry
				_ = json.Unmarshal(b, &list)
				back = list
			} else {
				var list []*procSession
				_ = json.Unmarshal(b, &list)
				back = list
			}
			again, _ := json.Marshal(back)
			var x, y any
			_ = json.Unmarshal(b, &x)
			_ = json.Unmarshal(again, &y)
			if !reflect.DeepEqual(x, y) {
				t.Errorf("%v %s does not round-trip:\n%s\n%s", args, key, b, again)
			}
		}
	}
	if raw := psOut(t, "--json"); !contains(raw, `"pid": 101`) || !contains(raw, `"start": "2026-12-28T10:01:00Z"`) || !contains(raw, `"match": "started here"`) {
		t.Fatalf("json lacks the identity:\n%s", raw)
	}
}

func TestPsRefusesUnknownArguments(t *testing.T) {
	psFixture(t)
	for _, args := range [][]string{{"--bogus"}, {"--all"}} {
		if err := psRun(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}
