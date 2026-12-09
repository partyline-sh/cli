package main

import (
	"encoding/json"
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
}

type boardColumn struct {
	Name  string      `json:"name"`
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
		c := boardCard{Title: r.Title, Repo: r.Repo, Detail: r.Detail, Where: r.Where, Why: r.Why, Note: r.Note}
		if it, ok := items[r.Backlog]; ok && r.Backlog != "" {
			c.Backlog, c.List, c.Movable = it.ID, it.Repo, it.Status == "" && !it.pinned()
		}
		cols[r.Section].Cards = append(cols[r.Section].Cards, c)
	}
	return cols
}

func boardWebRead(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Columns []boardColumn `json:"columns"`
	}{boardColumns(time.Now())})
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

// boardPageOpen starts `ptln usage --web --board` in a session of its own, so that it outlives
// the popup that asked for it; a server already running is reused. A variable so tests stand in.
var boardPageOpen = func() error {
	cmd := exec.Command(selfExe(), "usage", "--web", "--board")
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
