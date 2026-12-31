package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"syscall"
	"time"
)

// The Loops board on the local page: what the terminal board draws, the backlog included, and the
// one thing only the page does, moving a backlog item (loop_backlog_move.go). Reading needs the
// page's cookie; a move also needs its token in a header, like every request that changes
// anything (localpage.go).

// boardCard is one card as the page draws it.
type boardCard struct {
	Title  string `json:"title"`
	Repo   string `json:"repo"`
	Detail string `json:"detail,omitempty"`
	Where  string `json:"where,omitempty"`
	Why    string `json:"why,omitempty"`
	Note   string `json:"note,omitempty"`
	// A backlog item: its id, the list it is ordered in (its repository), and whether it can move.
	// A planned step of an approved batch has none of these: it is drawn and stays where it is.
	Backlog string `json:"backlog,omitempty"`
	List    string `json:"list,omitempty"`
	Movable bool   `json:"movable,omitempty"`
	// What the page's table shows besides: the repository without its worktree (what the filter
	// picks), how long since the card last changed, and its state in a few words with the colour
	// it is drawn in (ok, warn, fail, neutral, accent, work). The terminal board has its own.
	Project string `json:"project,omitempty"`
	Age     string `json:"age,omitempty"`
	Status  string `json:"status,omitempty"`
	Kind    string `json:"kind,omitempty"`
	// How a finished card ended: merged, ready, failed or stopped. Only in Done.
	Outcome string `json:"outcome,omitempty"`
	// The run a card in Needs you stands for: the page opens its screen from /api/loops/waiting.
	Run string `json:"run,omitempty"`
}

type boardColumn struct {
	Name  string      `json:"name"`
	Count int         `json:"count"`
	Cards []boardCard `json:"cards"`
}

// boardRows is the rows the terminal board draws; a variable so a test gives its own.
var boardRows = tabBoardRows

// boardColumns is the board, column by column, in the terminal board's order.
func boardColumns(now time.Time) []boardColumn {
	cols := make([]boardColumn, tabSections)
	for i := range cols {
		cols[i] = boardColumn{Name: tabSectionNames[i], Cards: []boardCard{}}
	}
	items := map[string]backlogItem{}
	if b, err := loadBacklog(); err == nil {
		for _, it := range b.Items {
			items[it.ID] = it
		}
	}
	for _, r := range boardRows(now) {
		c := boardCard{Title: r.Title, Repo: r.Repo, Detail: r.Detail, Where: r.Where, Why: r.Why, Note: r.Note, Project: r.Project}
		if r.RunID != "" {
			c.Age = tabAge(r.Age)
		}
		if it, ok := items[r.Backlog]; ok && r.Backlog != "" {
			c.Backlog, c.List, c.Movable = it.ID, it.Repo, it.Status == "" && !it.pinned()
			if !it.Added.IsZero() {
				c.Age = tabAge(now.Sub(it.Added))
			}
		}
		c.Status, c.Kind, c.Outcome = boardStatus(r)
		if r.Section == tabNeedsYou {
			c.Run = r.RunID
		}
		cols[r.Section].Cards = append(cols[r.Section].Cards, c)
	}
	for i := range cols {
		cols[i].Count = len(cols[i].Cards)
	}
	return cols
}

// boardStatus is a card's state for the page: a few words, the colour they are drawn in, and for a
// finished card how it ended. It says in words what the terminal board's last line says with
// glyphs (tabStateLine).
func boardStatus(r tabRow) (text, kind, outcome string) {
	switch {
	case r.Section == tabDone && r.State == loopStopped:
		return "stopped", "neutral", "stopped"
	case r.Section == tabDone && r.State == loopPRReady:
		word, out := "ready", "ready"
		if r.PRState == "merged" {
			word, out = "merged", "merged"
		}
		text = word
		if r.PR > 0 {
			text = fmt.Sprintf("PR #%d %s", r.PR, word)
		}
		switch r.CI {
		case "fail":
			return text + " · checks failing", "warn", out
		case "pending":
			return text + " · checks running", "ok", out
		}
		return text, "ok", out
	case r.Section == tabDone:
		return "failed", "fail", "failed"
	case !r.Reset.IsZero():
		return "resumes " + r.Reset.Local().Format("15:04"), "warn", ""
	case r.Section == tabNeedsYou && r.Dispute != "":
		return "dispute " + r.Dispute, "accent", ""
	case r.Section == tabNeedsYou && r.OpenP1 > 0:
		return fmt.Sprintf("%d open P1 · round %d of %d", r.OpenP1, r.Round, loopMaxRounds), "accent", ""
	case r.Section == tabNeedsYou && r.State == loopPaused:
		return "pick settings", "accent", ""
	case r.Section == tabNeedsYou:
		return "approve", "accent", ""
	case r.State == loopBaseline:
		return "baseline checks", "neutral", ""
	case r.State == loopPaused:
		return "paused", "warn", ""
	case r.Section == tabInReview:
		done := 0
		for _, c := range r.Chips {
			if c.Mark == "done" {
				done++
			}
		}
		if len(r.Chips) > 0 {
			return fmt.Sprintf("reviewing · %d of %d done", done, len(r.Chips)), "work", ""
		}
		return "reviewing", "work", ""
	case r.State == loopRevising:
		return "revising brief", "neutral", "" // as the terminal board says it
	case r.Section == tabInProgress:
		text, kind = "building", "work"
		if r.Round > 0 {
			text += fmt.Sprintf(" · round %d", r.Round)
		}
		if r.OpenP1 > 0 {
			text, kind = text+fmt.Sprintf(" · %d open P1", r.OpenP1), "warn"
		}
		if r.Age > tabQuietAfter && r.Builder == "" {
			text, kind = text+" · quiet", "warn"
		}
		return text, kind, ""
	case r.Section == tabPlanned:
		return r.Batch, "neutral", ""
	case r.Section == tabBacklog:
		switch r.Where {
		case "not started", "held", "unreadable":
			return r.Where, "warn", ""
		case "being written", "starting":
			return r.Where, "work", ""
		}
		return r.Where, "neutral", ""
	}
	return "", "neutral", ""
}

func boardWebRead(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Columns  []boardColumn `json:"columns"`
		DoneDays int           `json:"done_days"` // how long Done keeps a finished card
	}{boardColumns(time.Now()), int(tabBoardDoneFor / (24 * time.Hour))})
}

// boardWebMove moves one backlog item to before or after another. What is refused comes back as
// text the page shows.
func boardWebMove(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		ID     string `json:"id"`
		Target string `json:"target"`
		Place  string `json:"place"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&ask); err != nil || ask.ID == "" || ask.Target == "" {
		http.Error(w, "name the item to move, the item to put it next to, and before or after", http.StatusBadRequest)
		return
	}
	if err := backlogMove(ask.ID, ask.Target, ask.Place); err != nil {
		http.Error(w, "not moved: "+err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// boardPageOpen opens the web page on the board. A variable so tests stand in.
var boardPageOpen = func() error { return webPageStart("--board") }

// webPageStart runs `ptln web` in a session of its own, so that it outlives the popup that asked
// for it: it opens a sign-in link to the page the watcher serves, or serves the page itself when no
// watcher can (web_server.go).
func webPageStart(args ...string) error {
	cmd := exec.Command(selfExe(), append([]string{"web"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// boardRoutes adds the board to the local page.
func boardRoutes(page *localPage) {
	page.read("/board", func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.URL.Path = "/board.html"
		page.static.ServeHTTP(w, r)
	})
	page.read("/api/board", boardWebRead)
	page.change("/api/backlog/move", boardWebMove)
}
