package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// repoOrder is one repository's backlog ids in the order `ptln loop backlog ls` prints them.
func repoOrder(t *testing.T, repo string) string {
	t.Helper()
	out, err := backlogRun("ls")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 2 && strings.HasPrefix(f[0], "b") && strings.Contains(line, " "+repo+" ") {
			ids = append(ids, f[0])
		}
	}
	return strings.Join(ids, " ")
}

func TestBacklogMoveOnThePage(t *testing.T) {
	useTheme(t, "Midnight")
	items := sampleBacklog() // partyline: b10001, b10002; secfix: b20001
	added := items[0].Added
	items = append(items,
		backlogItem{ID: "b10003", Repo: "/work/partyline/.git", Title: "Third", Kind: backlogIdea, AddedBy: "person", Added: added, Order: 3},
		backlogItem{ID: "b10004", Repo: "/work/partyline/.git", Title: "Being written", Kind: backlogIdea, AddedBy: "person", Added: added, Order: 4, Status: backlogWriting})
	boardBacklog(t, items...)
	prevRows := boardRows
	t.Cleanup(func() { boardRows = prevRows })
	boardRows = func(now time.Time) []tabRow { return tabWithBacklog(sampleTabRows(now)) }

	w := newWebFixture(t)
	cookie := w.open()
	_, session := w.do(webAsk{path: "/api/session", cookie: cookie})
	var held struct{ Token string }
	if json.Unmarshal([]byte(session), &held) != nil || held.Token == "" {
		t.Fatalf("no header token: %q", session)
	}
	move := func(token, id, target, place string) (int, string) {
		body, _ := json.Marshal(map[string]string{"id": id, "target": target, "place": place})
		res, said := w.do(webAsk{method: http.MethodPost, path: "/api/backlog/move", cookie: cookie, token: token, body: string(body)})
		return res.StatusCode, said
	}

	// The board route and what it reads: the terminal board's columns, the backlog in its order.
	if res, body := w.do(webAsk{path: "/board", cookie: cookie}); res.StatusCode != 200 || !strings.Contains(body, "/static/order.js") || !strings.Contains(body, "/static/board.js") {
		t.Fatalf("/board: %d %q", res.StatusCode, body)
	}
	if res, _ := w.do(webAsk{path: "/board"}); res.StatusCode != http.StatusForbidden {
		t.Errorf("/board without the cookie: %d", res.StatusCode)
	}
	read := func() map[string][]boardCard {
		t.Helper()
		res, body := w.do(webAsk{path: "/api/board", cookie: cookie})
		var got struct{ Columns []boardColumn }
		if res.StatusCode != 200 || json.Unmarshal([]byte(body), &got) != nil || len(got.Columns) != int(tabSections) {
			t.Fatalf("/api/board: %d %q", res.StatusCode, body)
		}
		out := map[string][]boardCard{}
		for _, c := range got.Columns {
			out[c.Name] = c.Cards
		}
		return out
	}
	board := read()
	var drawn []string
	for _, c := range board["Backlog"] {
		drawn = append(drawn, fmt.Sprintf("%s:%v", c.Backlog, c.Movable))
	}
	if got := strings.Join(drawn, " "); got != "b10001:true b10002:true b10003:true b10004:false b20001:true" {
		t.Errorf("the page's Backlog column: %s", got)
	}
	if p := board["Planned"]; len(p) != 1 || p[0].Backlog != "" || p[0].Movable || p[0].Title == "" {
		t.Errorf("a planned step is drawn and does not move: %+v", p)
	}

	// A move needs the page's token; with it, before and after another item of the same repository.
	if code, _ := move("", "b10003", "b10001", "before"); code != http.StatusForbidden {
		t.Errorf("a move without the token header: %d", code)
	}
	if got := repoOrder(t, "partyline"); got != "b10001 b10002 b10003 b10004" {
		t.Fatalf("a refused move changed the order: %s", got)
	}
	if code, said := move(held.Token, "b10003", "b10001", "before"); code != http.StatusNoContent {
		t.Fatalf("before: %d %s", code, said)
	}
	if got := repoOrder(t, "partyline"); got != "b10003 b10001 b10002 b10004" {
		t.Errorf("after moving b10003 before b10001, ls says: %s", got)
	}
	if code, said := move(held.Token, "b10001", "b10002", "after"); code != http.StatusNoContent {
		t.Fatalf("after: %d %s", code, said)
	}
	if got := repoOrder(t, "partyline"); got != "b10003 b10002 b10001 b10004" {
		t.Errorf("after moving b10001 after b10002, ls says: %s", got)
	}
	// The terminal board draws the new order.
	boardGolden(t, "moved", backlogBoard(t))

	// What is refused, each with a reason the page shows.
	for what, c := range map[string]struct{ id, target, says string }{
		"across repositories": {"b20001", "b10001", "different repositories"},
		"a started item":      {"b10004", "b10003", "has started"},
		"a planned step":      {"chat as a popup, with pin-as-tab", "b10003", "only backlog items move"},
		"next to itself":      {"b10003", "b10003", "next to itself"},
	} {
		if code, said := move(held.Token, c.id, c.target, "before"); code != http.StatusConflict || !strings.Contains(said, c.says) {
			t.Errorf("%s: %d %q", what, code, said)
		}
	}
	if code, _ := move(held.Token, "b10003", "b10001", "sideways"); code != http.StatusConflict {
		t.Errorf("a place that is neither before nor after: %d", code)
	}
	if got := repoOrder(t, "partyline") + " | " + repoOrder(t, "secfix"); got != "b10003 b10002 b10001 b10004 | b20001" {
		t.Errorf("a refused move changed the order: %s", got)
	}

	// Two moves at once both apply, and the order stays one order: every item once, no key twice.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, m := range [][2]string{{"b10001", "b10003"}, {"b10002", "b10004"}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = move(held.Token, m[0], m[1], "before")
		}()
	}
	wg.Wait()
	b, err := loadBacklog()
	if err != nil || codes[0] != http.StatusNoContent || codes[1] != http.StatusNoContent {
		t.Fatalf("concurrent moves: %v %v", codes, err)
	}
	keys := map[int]bool{}
	for _, it := range b.sorted("/work/partyline/.git") {
		if keys[it.Order] {
			t.Errorf("two items share the order key %d", it.Order)
		}
		keys[it.Order] = true
	}
	if got := repoOrder(t, "partyline"); got != "b10001 b10003 b10002 b10004" {
		t.Errorf("after both moves: %s", got)
	}

	// Where an opened address lands: the board when asked for it, usage otherwise.
	for query, lands := range map[string]string{"&to=board": "/board", "": "/", "&to=elsewhere": "/"} {
		if res, _ := w.do(webAsk{path: "/?token=whatever" + query, cookie: cookie}); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != lands {
			t.Errorf("an address with %q lands on %q", query, res.Header.Get("Location"))
		}
	}
	// b on the Loops board asks for the page on the board; the menu's entry asks for usage.
	opened := 0
	m := backlogBoard(t)
	m.act.backlog.page = func() error { opened++; return nil }
	next, _ := m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if opened != 1 || !strings.Contains(next.(tabModel).deleteNote, "browser") {
		t.Errorf("b on the Loops board opened the page %d times: %q", opened, next.(tabModel).deleteNote)
	}
	for _, it := range tmuxCommandItems("ptln") {
		if it.key == menuWebPageKey && strings.Contains(strings.Join(it.run, " "), "--board") {
			t.Error("the menu's entry opens the board, not usage")
		}
	}
	if _, mode, err := usageArgs([]string{"--web", "--board"}); err != nil || !mode.board {
		t.Errorf("--web --board: %+v %v", mode, err)
	}
	if _, _, err := usageArgs([]string{"--board"}); err == nil {
		t.Error("--board without --web was accepted")
	}
}

// The file of the ordering function's tests names its five cases; the gate that runs them is
// `node --test localpage/_order.test.js`. The file is not embedded: its name starts with _.
func TestOrderScriptHasItsFiveCases(t *testing.T) {
	src, err := os.ReadFile("localpage/_order.test.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"drag before", "drag after", "position first", "position last", "position middle"} {
		if n := strings.Count(string(src), `test("`+name+`"`); n != 1 {
			t.Errorf("case %q appears %d times in localpage/_order.test.js", name, n)
		}
	}
	if n := strings.Count(string(src), "test(\""); n != 5 {
		t.Errorf("the file has %d cases, not exactly five", n)
	}
	if _, err := localPageFiles.ReadFile("localpage/_order.test.js"); err == nil {
		t.Error("the test file is embedded in the binary")
	}
	script, err := localPageFiles.ReadFile("localpage/order.js")
	if err != nil || !strings.Contains(string(script), "dropMove") || !strings.Contains(string(script), "positionMove") {
		t.Errorf("order.js is not embedded with both controls' functions: %v", err)
	}
	// Both controls go through it, and through nothing else.
	page, _ := localPageFiles.ReadFile("localpage/board.js")
	if !strings.Contains(string(page), "order.dropMove(") || !strings.Contains(string(page), "order.positionMove(") || strings.Count(string(page), "/api/backlog/move") != 1 {
		t.Error("board.js does not send both controls' moves through order.js")
	}
}

// The tick reads A at the head; a move on the page puts B first; the tick takes the lock. B is the
// head now: it starts if nothing holds it, and otherwise holds the queue with its own reason. A
// is never started, and nothing is started for an item that is held.
func TestBacklogMoveVersusAutoStart(t *testing.T) {
	for name, c := range map[string]struct {
		second  func(e *autoEnv) backlogItem // B, added after A
		atMove  func(e *autoEnv)             // what else changes between the read and the lock
		starts  int
		why     string // on B's card when it does not start
		stillIn int    // items left in the backlog
	}{
		// B's brief is its own, so what was started can be told from A's.
		"an eligible item starts": {second: func(e *autoEnv) backlogItem {
			return backlogAddItem(e.t, "--title", "B", "--brief", backlogFile(e.t, "other.md", batchBrief("Only B says this", "Do what B asks.")), "--checks", "true", "--repo", e.repo)
		}, starts: 1, stillIn: 1},
		"an idea holds": {second: func(e *autoEnv) backlogItem {
			return backlogAddItem(e.t, "--title", "B", "--idea", "think about it", "--repo", e.repo)
		}, why: "needs a brief", stillIn: 2},
		"a failed start holds": {second: func(e *autoEnv) backlogItem {
			it := e.brief("B")
			if err := backlogEdit(it.ID, func(it *backlogItem) error { it.Reason = "its last start failed"; return nil }); err != nil {
				e.t.Fatal(err)
			}
			return it
		}, why: "its last start failed", stillIn: 2},
		"an account under the threshold holds": {second: func(e *autoEnv) backlogItem { return e.brief("B") },
			atMove: func(e *autoEnv) { e.quota = readings(80, 80, 10, 80) }, why: "allowance left, under 15%", stillIn: 2},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			a := e.brief("A")
			time.Sleep(2 * time.Millisecond) // B is the newer item
			b := c.second(e)
			moved := false
			prev := backlogAutoBeforeLock
			t.Cleanup(func() { backlogAutoBeforeLock = prev })
			backlogAutoBeforeLock = func() {
				if moved {
					return
				}
				moved = true
				if err := backlogMove(b.ID, a.ID, "before"); err != nil {
					t.Fatal(err)
				}
				if c.atMove != nil {
					c.atMove(e)
				}
			}
			e.tick()
			if !moved {
				t.Fatal("the tick never reached the lock with A at the head")
			}
			left := backlogItems(t)
			if e.starts() != c.starts || len(left) != c.stillIn {
				t.Fatalf("%d started, %d left in the backlog: %+v", e.starts(), len(left), left)
			}
			for _, it := range left {
				if it.ID == a.ID && (it.Status != "" || it.Reason != "" || it.Held != "") {
					t.Errorf("A was touched: %+v", it)
				}
				if it.ID == b.ID && !strings.Contains(it.Held+" "+it.Reason, c.why) {
					t.Errorf("B does not say why it holds the queue (%q): held %q, reason %q", c.why, it.Held, it.Reason)
				}
			}
			if c.starts == 1 {
				started := (*e.loops)[0].f.briefs[0]
				if a.Briefs[0] == b.Briefs[0] {
					t.Fatal("fixture: A and B have the same brief, so the one started cannot be told")
				}
				if left[0].ID != a.ID || started != b.Briefs[0] || started == a.Briefs[0] {
					t.Errorf("the item started was not B: %q", started)
				}
			}
		})
	}
}
