package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

// What the screens draw the same way: the brand and the accounts' limits, the tab strip with
// what needs the person on each screen, and the line of keys every screen has. The data is read in
// a command (screenChrome.load), never while drawing.

// screenChromeLoaded is the limits and the other screens' counts, read off the paint path.
type screenChromeLoaded struct {
	limits menuQuota
	counts map[screenID]int
}

type screenChromeTick struct{}

// screenChromeEvery is how often the counts and limits are read again while a screen stays open.
const screenChromeEvery = 15 * time.Second

// screenChromeRead reads for the screen `on`; a variable so a test can count the reads.
var screenChromeRead = readScreenChrome

// load reads what the screen `on` cannot see from its own data. A model built outside a program
// (a test's, the contact sheet's) reads nothing.
func (c screenChrome) load(on screenID) tea.Cmd {
	if !c.reads {
		return nil
	}
	return func() tea.Msg { return screenChromeRead(on) }
}

// update takes the chrome's own messages; ok is false for anything else.
func (c *screenChrome) update(on screenID, msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case screenChromeLoaded:
		c.limits, c.counts = msg.limits, msg.counts
		return tea.Tick(screenChromeEvery, func(time.Time) tea.Msg { return screenChromeTick{} }), true
	case screenChromeTick:
		return c.load(on), true
	}
	return nil, false
}

// readScreenChrome counts what needs the person on each screen and reads the limits of the two
// default accounts, the same on every screen (the menu lists the accounts its panes use under
// the header). The menu is not given its sessions' states, which it reads itself.
func readScreenChrome(on screenID) screenChromeLoaded {
	out := screenChromeLoaded{counts: map[screenID]int{}}
	out.limits = readMenuQuota([]limitAccount{{"claude", configHome("claude")}, {"codex", configHome("codex")}})
	if on != screenSessions {
		items := tmuxMenuItems()
		applyMenuStatuses(items, tmuxSessionStatuses(items))
		out.counts[screenSessions] = menuWaiting(items)
	}
	out.counts[screenJobs] = jobsNeedingYou()
	out.counts[screenLoops] = loopsNeedingYou(tabBoardRows(time.Now()))
	return out
}

// menuWaiting is how many open sessions wait on the person.
func menuWaiting(items []tmuxMenuItem) int {
	n := 0
	for _, it := range items {
		if it.paneID != "" && it.status == "waiting" {
			n++
		}
	}
	return n
}

// jobsNeedingYou is how many things the Jobs screen lists under NEEDS YOU. Nothing is read, and
// nothing created, on a machine with no registered jobs.
func jobsNeedingYou() int {
	home, err := os.UserHomeDir()
	if err != nil || !fileExists(filepath.Join(home, ".partyline", "jobs", "repos.json")) {
		return 0
	}
	rows, err := newJobsActions(home, jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}, nil).Rows()
	if err != nil {
		return 0
	}
	return jobsAttentionCount(rows)
}

func jobsAttentionCount(rows []jobRow) int {
	n := 0
	for _, r := range rows {
		n += len(jobsAttention(r))
	}
	return n
}

// loopsNeedingYou is how many loops wait for an approval or a ruling.
func loopsNeedingYou(rows []tabRow) int {
	n := 0
	for _, r := range rows {
		if r.Section == tabNeedsYou {
			n++
		}
	}
	return n
}

// screenTall says a window of h rows has room for the header on its own rows: the brand, a blank
// row, the tab strip, a rule, and a blank row under a screen's own heading. A shorter window
// puts the brand and the strip on one row and drops the blank rows, so that the header and the
// shared keys cost its content no more than a row.
func screenTall(h int) bool { return h >= 40 }

// screenChromeTop is how many rows the header takes in a window h rows tall.
func screenChromeTop(h int) int {
	if screenTall(h) {
		return 4
	}
	return 2
}

// header is the top of a screen, w cells wide: the brand with the limits at the right, the tab
// strip with `on` highlighted, and a rule. own is what needs the person on this screen, counted
// by the screen from what it shows, or -1 where it shows none of it and the count read is used.
func (c screenChrome) header(st gateStyle, on screenID, w, h, own int) []string {
	brand := st.fg(st.th.Focus).Bold(true).Render("☎ partyline")
	rule := st.fg(st.th.Rule).Render(strings.Repeat("─", max(w, 0)))
	right := func(line string) string {
		limits := c.limitsLine(st, time.Now())
		if limits == "" || ansix.StringWidth(line)+3+ansix.StringWidth(limits) > w {
			return line
		}
		return line + strings.Repeat(" ", w-ansix.StringWidth(line)-ansix.StringWidth(limits)) + limits
	}
	if screenTall(h) {
		return []string{right(brand), "", c.tabs(st, on, w, own), rule}
	}
	// One row: the strip beside the brand where both fit, the strip alone where they do not.
	const brandW = 14 // "☎ partyline" and the gap after it
	strip := c.tabs(st, on, w, own)
	if w >= brandW+20 {
		// tabs cuts a strip too wide even without names: beside the brand only a whole one.
		if beside := c.tabs(st, on, w-brandW, own); ansix.StringWidth(beside) <= w-brandW && !strings.HasSuffix(ansix.Strip(beside), "…") {
			strip = brand + "   " + beside
		}
	}
	return []string{right(strip), rule}
}

// limitsLine is each account's week left, "Claude 19% week   Codex 47% week", the percentage in
// the warning colour when little is left. An account with no reading is left out.
func (c screenChrome) limitsLine(st gateStyle, now time.Time) string {
	var parts []string
	for _, r := range c.limits {
		left, ok := quotaRemaining(r.Quota.Week, now)
		if !ok {
			continue
		}
		pct := st.text(fmt.Sprintf("%d%%", left))
		if left <= quotaLow {
			pct = st.fg(st.th.Warning).Render(fmt.Sprintf("%d%%", left))
		}
		parts = append(parts, st.muted(menuCell(r.Label, min(24, ansix.StringWidth(r.Label)))+" ")+pct+st.faint(" week"))
	}
	return strings.Join(parts, "   ")
}

// tabs is the strip: each screen's key and name, the one showing in reverse, and beside a name
// the count of what needs the person there, then ⇧W, the web page. A strip too wide for w keeps the
// names of the screen showing only; a screen run outside the window has no other screen to name.
func (c screenChrome) tabs(st gateStyle, on screenID, w, own int) string {
	draw := func(names bool) string {
		var parts []string
		for _, id := range screenOrder {
			if c.solo && id != on {
				continue
			}
			count := c.counts[id]
			if id == on && own >= 0 {
				count = own
			}
			var tab string
			switch {
			case id == on:
				tab = st.fg(st.th.Focus).Bold(true).Reverse(true).Render(" " + string(id) + " " + screenNames[id] + " ")
			case names:
				tab = st.fg(st.th.Focus).Bold(true).Render(" "+string(id)+" ") + st.muted(screenNames[id])
			default:
				tab = st.fg(st.th.Focus).Bold(true).Render(" " + string(id))
			}
			if count > 0 {
				tab += " " + st.fg(st.th.Warning).Render(fmt.Sprint(count))
			}
			parts = append(parts, tab)
		}
		// ⇧W last, set apart by ↗: it opens the browser rather than a screen (webKey).
		web := st.fg(st.th.Focus).Bold(true).Render(" " + menuWebPageKey + " ")
		if names {
			web += st.muted("Web page ↗")
		} else {
			web += st.muted("↗")
		}
		return strings.Join(append(parts, web), "   ")
	}
	strip := draw(true)
	if ansix.StringWidth(strip) > w {
		strip = draw(false)
	}
	return ansix.Truncate(strip, max(w, 0), "…")
}

// screenKeys says which of the shared keys a screen has, for the last line.
type screenKeys struct {
	search bool   // / searches
	help   bool   // ? lists the keys
	esc    string // what esc does: "close", "back"; "" leaves it out
}

// keysLine is the line every screen ends with: the switch keys and ⇧W, then the shared keys this
// screen has. A screen that cannot switch (while a form has the keys) offers neither; one run
// outside the window has only ⇧W (webKey). Where the line does not fit, the switch keys are
// described shorter before anything is cut.
func (c screenChrome) keysLine(st gateStyle, w int, k screenKeys, switching bool) string {
	line := func(desc string) string {
		var pairs []string
		switch {
		case switching && !c.solo:
			pairs = append(pairs, "S O J L U D "+menuWebPageKey, desc)
		case switching:
			pairs = append(pairs, menuWebPageKey, "web page")
		}
		if k.search {
			pairs = append(pairs, "/", "search")
		}
		if k.help {
			pairs = append(pairs, "?", "keys")
		}
		if k.esc != "" {
			pairs = append(pairs, "esc", k.esc)
		}
		var parts []string
		for i := 0; i+1 < len(pairs); i += 2 {
			parts = append(parts, st.fg(st.th.Focus).Bold(true).Render(pairs[i])+" "+st.faint(pairs[i+1]))
		}
		return strings.Join(parts, "   ")
	}
	out := line("switch screen · " + menuWebPageKey + " web page")
	if ansix.StringWidth(out) > w {
		out = line("screens · web page")
	}
	return ansix.Truncate(out, max(w, 0), "…")
}

// screenHints is a screen's own keys in the quiet colour, "↑↓ move   ⏎ open", wrapped to w: the
// accent is kept for the shared line under them.
func screenHints(st gateStyle, w int, hints ...string) []string {
	var lines []string
	line := ""
	for _, h := range hints {
		if h == "" {
			continue
		}
		next := h
		if line != "" {
			next = line + "   " + h
		}
		if line != "" && ansix.StringWidth(next) > w {
			lines = append(lines, st.faint(line))
			next = h
		}
		line = next
	}
	if line != "" {
		lines = append(lines, st.faint(ansix.Truncate(line, max(w, 0), "…")))
	}
	return lines
}
