// Package traymenu builds the menu bar companion's menu from `ptln state`: what each row says, which
// rows are information (disabled) and which act. It draws nothing, so it is tested without a menu
// bar (cmd/ptln-tray renders it with systray).
//
// THE GUARDRAIL stays: the tray shows state and offers control. The one line of a session's own
// text it shows is the start of its title, for a session waiting on you, and never for a session
// inside a data boundary: there it says "waiting" and nothing more, as the ctrl-\ menu does.
package traymenu

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// State mirrors `ptln state`. Unknown fields are ignored and missing ones hide their rows, so a
// newer CLI never breaks an older tray, nor an older CLI a newer one.
type State struct {
	Version    string      `json:"version"`
	Update     string      `json:"update,omitempty"`
	Sessions   []Session   `json:"sessions"`
	Waiting    int         `json:"waiting"`
	Loops      *Loops      `json:"loops,omitempty"`
	Limits     []Limit     `json:"limits,omitempty"`
	Boundaries *Boundaries `json:"boundaries,omitempty"`
	Phone      *Phone      `json:"phone,omitempty"`
	Web        *Web        `json:"web,omitempty"`
	RateLimit  *RateLimit  `json:"rate_limit,omitempty"`
}

// Session is one session Partyline has open.
type Session struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Dir     string `json:"dir,omitempty"`
	Title   string `json:"title,omitempty"`
	Status  string `json:"status,omitempty"` // waiting | active | idle
	Pane    string `json:"pane,omitempty"`
	Tab     string `json:"tab,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Since   string `json:"since,omitempty"` // RFC 3339: when it entered its state, when known
	Elapsed string `json:"elapsed,omitempty"`
	Bound   bool   `json:"bound,omitempty"`
}

type Loops struct {
	NeedYou int `json:"need_you"`
	Running int `json:"running"`
}

// Limit is one account's allowance left, in percent; nil when not known.
type Limit struct {
	Label string `json:"label"`
	Five  *int   `json:"five_hour,omitempty"`
	Week  *int   `json:"week,omitempty"`
}

type Boundaries struct {
	Count   int `json:"count"`
	Restart int `json:"restart"` // sessions that need a restart for a boundary's read block
}

type Phone struct {
	Paired int  `json:"paired"`
	Relay  bool `json:"relay"` // a relay is set up on this machine
}

type Web struct {
	Running bool   `json:"running"`
	Address string `json:"address,omitempty"`
	Blocked int    `json:"blocked,omitempty"` // the port another program holds
}

type RateLimit struct {
	ResetAt string `json:"reset_at,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Actions a row can carry. Focus rows carry the pane after a colon.
const (
	ActFocus   = "focus"
	ActWeb     = "web"
	ActBoard   = "board"
	ActManager = "manager"
)

// Row is one menu item: info when Action is "".
type Row struct {
	Title  string
	Action string
}

// Menu is the menu, slot by slot, in the order cmd/ptln-tray lays it out.
type Menu struct {
	Title      string
	Update     string // "" hides it
	Limit      string // the provider refusing work; "" hides it
	Summary    string
	Waiting    []Row // at most MaxWaiting
	MoreWait   string
	AllTitle   string
	All        []Row // the submenu: a heading row per state, then its sessions
	Loops      Row
	Allowances []string
	Boundaries Row
	Phone      string
	Web        Row
	Tooltip    string
	Badge      string
}

const (
	MaxWaiting = 6
	MaxAll     = 40
	textMax    = 48
)

// Build is the menu for state s at now.
func Build(s State, now time.Time) Menu {
	m := Menu{Title: Title(s.Version)}
	if s.Update != "" {
		m.Update = "Update available: v" + strings.TrimPrefix(s.Update, "v") + " · ptln upgrade"
	}
	if rl := s.RateLimit; rl != nil {
		m.Limit = "⏸ Blocked — needs usage credits or model access"
		if t, err := time.Parse(time.RFC3339, rl.ResetAt); err == nil {
			m.Limit = "⏸ Rate limited — resets " + t.Local().Format("3:04 PM")
		} else if rl.Note != "" {
			m.Limit = "⏸ Blocked — " + rl.Note
		}
	}
	waiting, working := 0, 0
	for _, x := range s.Sessions {
		switch x.Status {
		case "waiting":
			waiting++
		case "active":
			working++
		}
	}
	switch n := len(s.Sessions); {
	case n == 0:
		m.Summary = "No sessions open"
	case waiting > 0:
		m.Summary = fmt.Sprintf("%d open · %d waiting on you", n, waiting)
	default:
		m.Summary = fmt.Sprintf("%d open · %d working", n, working)
	}
	m.Tooltip = "Partyline — " + m.Summary
	if waiting > 0 {
		m.Badge = fmt.Sprint(waiting)
	}
	for _, x := range waitingFirst(s.Sessions) {
		if x.Status != "waiting" {
			break
		}
		if len(m.Waiting) == MaxWaiting {
			m.MoreWait = fmt.Sprintf("…and %d more waiting", waiting-MaxWaiting)
			break
		}
		m.Waiting = append(m.Waiting, Row{Title: "● " + waitingLine(x, now), Action: focus(x)})
	}
	if len(s.Sessions) > 0 {
		m.AllTitle = fmt.Sprintf("All sessions (%d)", len(s.Sessions))
		m.All = allRows(s.Sessions, now)
	}
	if l := s.Loops; l != nil {
		m.Loops = Row{Title: fmt.Sprintf("Loops: %d need you · %d running", l.NeedYou, l.Running), Action: ActBoard}
	}
	for _, l := range s.Limits {
		parts := []string{}
		if l.Five != nil {
			parts = append(parts, fmt.Sprintf("5h %d%% left", *l.Five))
		}
		if l.Week != nil {
			parts = append(parts, fmt.Sprintf("week %d%% left", *l.Week))
		}
		if len(parts) > 0 {
			m.Allowances = append(m.Allowances, l.Label+": "+strings.Join(parts, " · "))
		}
	}
	if b := s.Boundaries; b != nil && b.Count > 0 {
		t := fmt.Sprintf("%d %s", b.Count, plural(b.Count, "boundary", "boundaries"))
		if b.Restart > 0 {
			t += fmt.Sprintf(" · %d %s restart", b.Restart, plural(b.Restart, "session needs a", "sessions need a"))
		}
		m.Boundaries = Row{Title: t, Action: ActManager}
	}
	if p := s.Phone; p != nil && (p.Paired > 0 || p.Relay) {
		m.Phone = fmt.Sprintf("Phone: %d paired", p.Paired)
		if p.Relay {
			m.Phone += " · relay set up"
		} else {
			m.Phone += " · no relay"
		}
	}
	m.Web = Row{Title: "Open web page", Action: ActWeb}
	if w := s.Web; w != nil {
		switch {
		case w.Running:
			m.Web.Title += " · " + w.Address
		case w.Blocked != 0:
			m.Web.Title += fmt.Sprintf(" · port %d is taken by another program; run ptln web --port N", w.Blocked)
		default:
			m.Web.Title += " · not running"
		}
	}
	return m
}

// Title is the header row: "Partyline v1.2.3", or a dev build as it is.
func Title(version string) string {
	t := "Partyline"
	if version != "" {
		if version[0] >= '0' && version[0] <= '9' {
			t += " v" + version
		} else {
			t += " " + version
		}
	}
	return t
}

func focus(x Session) string {
	if x.Pane == "" {
		return ActManager
	}
	return ActFocus + ":" + x.Pane
}

// name is the engine and the tab title, or the folder when the tab has no title.
func name(x Session) string {
	t := x.Tab
	if t == "" {
		t = x.Dir
	}
	if t == "" {
		return x.Tool
	}
	return x.Tool + " · " + clip(t, 32)
}

// waitingLine is "claude · tab — the start of its title, 4m", without the title inside a boundary.
func waitingLine(x Session, now time.Time) string {
	line := name(x)
	switch {
	case x.Bound:
		line += " — waiting"
	case x.Title != "":
		line += " — " + clip(firstLine(x.Title), textMax)
	}
	if d := since(x, now); d != "" {
		line += ", " + d
	}
	return line
}

var stateOrder = []struct{ status, heading string }{{"waiting", "Waiting on you"}, {"active", "Working"}, {"idle", "Idle"}}

func allRows(ss []Session, now time.Time) []Row {
	var rows []Row
	for _, g := range stateOrder {
		var group []Session
		for _, x := range ss {
			if x.Status == g.status || g.status == "idle" && x.Status != "waiting" && x.Status != "active" {
				group = append(group, x)
			}
		}
		if len(group) == 0 {
			continue
		}
		rows = append(rows, Row{Title: fmt.Sprintf("%s (%d)", g.heading, len(group))})
		for _, x := range group {
			t := "   " + name(x)
			if x.Status == "active" && x.Elapsed != "" {
				t += ", " + x.Elapsed
			} else if d := since(x, now); d != "" {
				t += ", " + d
			}
			rows = append(rows, Row{Title: t, Action: focus(x)})
		}
	}
	if len(rows) > MaxAll {
		rows = append(rows[:MaxAll-1], Row{Title: fmt.Sprintf("…and %d more in the session manager", len(rows)-MaxAll+1), Action: ActManager})
	}
	return rows
}

func waitingFirst(ss []Session) []Session {
	out := append([]Session(nil), ss...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Status == "waiting" && out[j].Status != "waiting" })
	return out
}

func since(x Session, now time.Time) string {
	t, err := time.Parse(time.RFC3339, x.Since)
	if err != nil {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Render is the menu as text, the way it reads in the menu bar: "-" a separator, "  " an item that
// does something, "· " information, and "▸" a submenu with its items indented.
func Render(m Menu) string {
	var b strings.Builder
	info := func(s string) {
		if s != "" {
			b.WriteString("· " + s + "\n")
		}
	}
	act := func(r Row) {
		if r.Title == "" {
			return
		}
		if r.Action == "" {
			info(r.Title)
			return
		}
		b.WriteString("  " + r.Title + "\n")
	}
	sep := func() { b.WriteString("-\n") }
	info(m.Title)
	info(m.Update)
	info(m.Limit)
	sep()
	info(m.Summary)
	for _, r := range m.Waiting {
		act(r)
	}
	info(m.MoreWait)
	if m.AllTitle != "" {
		b.WriteString("  " + m.AllTitle + " ▸\n")
		for _, r := range m.All {
			if r.Action == "" {
				b.WriteString("      · " + r.Title + "\n")
			} else {
				b.WriteString("        " + r.Title + "\n")
			}
		}
	}
	sep()
	act(m.Loops)
	for _, a := range m.Allowances {
		info(a)
	}
	act(m.Boundaries)
	info(m.Phone)
	act(m.Web)
	sep()
	b.WriteString("  Open session manager\n  ✓ Desktop notifications\n-\n  Quit tray\n")
	return b.String()
}
