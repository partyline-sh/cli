package main

// The ctrl-\ menu, as a real ptln modal. tmux's native display-menu couldn't be taught
// Left/Right navigation or the brand beyond border colors, and the field verdict was that it
// read as a second control interface. So the menu is now ours: a display-popup (centered —
// where people look) whose rounded amber border comes from the popup styling in the conf,
// running this TUI inside. All four arrows move, ⏎ opens, the printed hotkey fires directly,
// esc closes with nothing changed.

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

type tmuxMenuItem struct {
	observed    bool
	since       time.Time
	elapsed     string
	activity    string
	subs        []menuSub // the work it has handed off, listed under its row (tmux_menu_subagents.go)
	dir         string
	model       string
	launchModel string   // the model partyline started it on (Spec.LaunchModel), "" when none
	argv        []string // the command partyline recorded for the pane (Spec.Argv), nil when none
	nativeID    string   // the engine's own session id recorded on the pane (@ptln_key), "" if none
	rulesTag    string   // the boundary rules it was started under (@ptln_rules, boundary_rules_tag.go)
	accountHome string
	engine      string // pane spec engine, searchable independently of the label
	label       string
	key         string // printed hotkey ("" = none); matched case-sensitively (n vs N differ)
	alt         string // a second hotkey that fires the same row, not printed (muscle-memory alias)
	num         string // window index, shown in the gutter even when too wide to be a hotkey
	ref         string // num, or num.n for the n-th session of a split window (rowRef)
	paneID      string // session row: the pane it names (selection previews it live)
	phone       bool   // session row: phone access is on for it (the ☎ in its row)
	// bound is a session row's data boundary, if any (tmux_menu_boundary.go). boundNote is what
	// the row says about the boundaries when it is in none: started above one, or a restart is
	// needed for the read block; stale is that last.
	bound     boundaryMark
	boundNote string
	stale     bool
	staleFor  []string // the boundaries (boundaryGroup.key) stale is for; staleUnknown when not known
	// head is a boundary's row on Sessions, and onSessions marks it and the "no boundary"
	// heading as rows of that tab (tmux_menu_bound_rows.go).
	head       *boundHead
	onSessions bool
	// status is the session's live state, right-aligned on the row: "waiting" (its agent stopped
	// and the next move is YOURS) or "active" (working). "" for command rows and for panes whose
	// state is unknowable from here (a shell window, an untagged run). See tmuxSessionStatuses.
	status  string
	sessKey string // the llms session id behind a session row — statuses key on it
	run     []string
	target  rune // 'w'/'p': append the ACTIVE window/pane at act time — selection moves it
	// merge/break rearrange the split instead of appending a target: see pick().
	merge bool
	brk   bool
	// rename: after this command runs, re-derive the window's name from the sessions still in it.
	// Closing one half of a pair left the survivor wearing the DEAD session's name — a tab reading
	// "codex · abc-cloud-aggreg" over a pane running ABC POS, naming a session that no longer
	// existed and misnaming the one that did.
	rename  bool
	sep     bool
	confirm bool // destructive: first pick arms, second pick acts — confirmed in THIS modal
	// stops: closing also stops what the session started (proc_close.go); running and
	// runningStop are a session row's "N running · :port" and how many a close would stop.
	stops       bool
	running     string
	runningStop int
}

// tmuxMenuItems composes the menu: every session, then the commands. Command targets are
// resolved when the command RUNS, not when the menu opens — arrowing through session rows
// switches the live pane (the ribbon follows the menu), so "close this session" must mean
// the one highlighted now, never a snapshot from open time.
// Statuses are applied SEPARATELY (applyMenuStatuses): computing them means scanning every
// session store on the machine (~300ms), and paying that before first paint — twice, since
// the popup's height sizing built the items too — is what made the menu lag. The menu now
// paints instantly and the statuses arrive on the rows a beat later.

// paneRow is one row of the session list, after the feed has been filtered out.
type paneRow struct {
	id, idx, name, active, spec string
	dir                         string
	cmd                         string // pane_current_command — names a spec-less pane for what it is
	key                         string // @ptln_key: the engine's session id, once it is known
	rules                       string // @ptln_rules: the boundary rules it started under
}

// parseSessionPanes splits the pane list into the rows that are SESSIONS, and a count of session
// panes per window.
//
// The activity feed is a pane, and this list is one row per pane — so without filtering it
// appeared as a second row for whatever window it was opened beside, sharing that window's name
// and number: two rows reading "3 DEPOT MANAGER", one of which could not be previewed, closed or
// merged as a session. "Close the highlighted session" then pointed at the wrong thing half the
// time.
//
// The count excludes feed panes too, because it decides whether a window is shared by two agents
// and therefore whether rows are renamed by their own spec. One agent plus a feed is one agent.
func parseSessionPanes(rows []string) ([]paneRow, map[string]int) {
	var kept []paneRow
	perWindow := map[string]int{}
	for _, line := range rows {
		f := strings.SplitN(line, "\t", 11)
		if len(f) < 7 {
			continue
		}
		if strings.TrimSpace(f[6]) == "1" {
			continue // the feed is not a session
		}
		cmd := ""
		if len(f) > 7 {
			cmd = strings.TrimSpace(f[7])
		}
		dir := ""
		if len(f) > 8 {
			dir = f[8]
		}
		key := ""
		if len(f) > 9 {
			key = strings.TrimSpace(f[9])
		}
		rules := ""
		if len(f) > 10 {
			rules = strings.TrimSpace(f[10])
		}
		kept = append(kept, paneRow{dir: dir, id: f[0], idx: f[1], name: f[2], active: f[3], spec: f[5], cmd: cmd, key: key, rules: rules})
		perWindow[f[1]]++
	}
	return kept, perWindow
}

func tmuxMenuItems() []tmuxMenuItem {
	self := selfExe()
	var items []tmuxMenuItem
	seen := map[string]bool{}
	// One row per PANE, not per window: merged sessions share a window, and a window-shaped list
	// would show one row for two agents — leaving the second with no way to be picked, previewed
	// or broken back out.
	out, _ := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F",
		"#{pane_id}\t#{window_index}\t#{window_name}\t#{window_active}#{pane_active}\t#{window_panes}\t#{@ptln_spec}\t#{?@ptln_chat_dock,1,#{@ptln_feed}}\t#{pane_current_command}\t#{pane_current_path}\t#{@ptln_key}\t#{@ptln_rules}").Output()
	kept, sessionPanes := parseSessionPanes(strings.Split(strings.TrimSpace(string(out)), "\n"))
	nth := map[string]int{}
	for _, r := range kept {
		id, idx, name, active := r.id, r.idx, r.name, r.active
		panes := strconv.Itoa(sessionPanes[idx])
		label, sessKey, engine, home, model, dir, launchModel := name, "", "", "", "", "", ""
		var argv []string
		if sp, ok := decodePaneSpec(r.spec); ok {
			argv = sp.Argv
			// A shared window's name describes only whoever opened it first, so each merged
			// session is named by its own spec instead.
			if panes != "1" && sp.Label != "" {
				label = sp.Label
			}
			dir = sp.Dir
			sessKey, engine, home, model, launchModel = sp.Key, sp.Engine, sp.AccountHome, specModel(sp), sp.LaunchModel
			if engine == "" && len(sp.Argv) > 0 {
				engine = filepath.Base(sp.Argv[0])
			}
		} else if panes != "1" {
			// A pane with NO session spec in a shared window is a plain shell — the thing the old
			// `|` binding opened. Without this it inherited the window's name, so a session and a
			// stray shell rendered as two identical rows under one index, and the only way to tell
			// which was which was to open them. Name it for what it is.
			label = name + "  · " + shellPaneLabel(r.cmd)
		}
		if dir == "" {
			dir = r.dir
		}
		if engine == "" {
			// A tab opened by hand has no spec. Its row still says which agent is in it.
			engine = commandEngine(r.cmd)
		}
		nativeID := ""
		if nativeSessionID(r.key) {
			nativeID = r.key
		}
		if active == "11" {
			label += "  ◀"
		}
		key := ""
		// The digit hotkey is the window index, so it can only belong to one row of a merged
		// pair — arrows and ⏎ reach the rest.
		if len(idx) == 1 && !seen[idx] {
			key, seen[idx] = idx, true
		}
		// The index shows in the key column for EVERY window, bound or not. It used to also be
		// glued to the front of the label, so single-digit rows read "2  2·ABC ERPX MCP" while
		// double-digit ones read "10·LANDFINDER" — the same number twice, inconsistently.
		items = append(items, tmuxMenuItem{label: label, key: key, num: idx, paneID: id, sessKey: sessKey, nativeID: nativeID, engine: engine, accountHome: home, model: model, launchModel: launchModel, argv: argv, dir: dir, rulesTag: r.rules, ref: paneRef(idx, sessionPanes[idx], nth)})
	}
	menuPhoneMarks(items)
	items = append(items, tmuxCommandItems(self)...)
	return items
}

// tmuxSessionStatuses maps session id → "waiting" | "active" for every LIVE session on this
// machine — the same tail-read `ptln state` feeds the tray from, run once per menu open (the
// popup is a fresh process each time, so once per open is once, full stop). This is what turns
// the menu from a list of names into a status wall: which agents stopped and are waiting on YOU
// versus which are still working, visible before you pick where to land.
//
// Panes without a resolvable session (a shell window, an untagged run window) simply have no
// entry, and their rows render without a status — honest silence rather than a guess.
func tmuxSessionStatuses(items []tmuxMenuItem) menuStatuses {
	return tmuxSessionStatusesFrom(items, collectSessions())
}

// tmuxSessionStatusesFrom is tmuxSessionStatuses from a session scan the caller already made.
func tmuxSessionStatusesFrom(items []tmuxMenuItem, all []aiSession) menuStatuses {
	out := menuStatuses{}
	byID := make(map[string]aiSession, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	for _, s := range all {
		if s.Live && s.Status != "" {
			state := menuSessionState{status: s.Status}
			if s.Status == "waiting" {
				state.since = s.LastActive
			}
			out[s.ID] = state
		}
	}
	watcher := loadWatcherState()
	found := map[string]*aiSession{} // pane → its history, for the activity read below
	doing := map[string]string{}     // pane → the watcher's last tool call for it
	var read []string
	for _, it := range items {
		if it.paneID != "" && accountEnv(it.engine) != "" {
			read = append(read, it.paneID)
		}
	}
	screens := tmuxCaptureScreens(read) // one tmux process for every pane
	for _, it := range items {
		if it.paneID == "" {
			continue
		}
		if accountEnv(it.engine) == "" {
			// No screen is read for these. An opencode session opened by its id still has a
			// store to read what it is doing from.
			if s, ok := byID[it.sessKey]; ok && it.sessKey != "" && s.Tool == "opencode" {
				found[it.paneID] = &s
			}
			continue
		}
		state := out[it.sessKey]
		if sess := menuSession(it, byID, all); sess != nil {
			found[it.paneID], state.model = sess, latestTranscriptModel(*sess)
		}
		screen, ok := screens[it.paneID]
		if !ok {
			continue
		}
		activity := screenActivity(screenBottom(screen, 15))
		switch activity.State {
		case "working":
			state.status = "active"
			state.since = time.Time{}
		case "approval":
			state.status = "waiting"
		default:
			if state.status == "" {
				state.status = "idle"
			}
		}
		if state.status == "active" {
			state.elapsed = activity.Elapsed
			state.detail = activity.Verb
			if strings.EqualFold(state.detail, "working") {
				state.detail = ""
			}
			if a := watcher.Activity[it.sessKey]; a.State == "working" {
				doing[it.paneID] = a.Doing
			}
		}

		out[it.paneID] = state
	}
	menuBoundaryStates(items, out)
	menuBoundaryNotes(items, out)
	menuActivityStates(items, out, found, doing, loadContractors(), time.Now())
	for pane := range dispatchHeld() {
		state := out[pane]
		state.taskHeld = true
		out[pane] = state
	}
	return out
}

// applyMenuStatuses fills the status column from the session scan — called off the paint
// path, because the scan is the expensive part (see tmuxMenuItems).
func applyMenuStatuses(items []tmuxMenuItem, statuses menuStatuses) {
	for i, it := range items {
		s, ok := statuses[it.paneID]
		if !ok {
			s = statuses[it.sessKey]
		}
		observed := false
		if (s.status == "waiting" || s.status == "active") && s.since.IsZero() {
			if it.status == s.status && !it.since.IsZero() {
				s.since, observed = it.since, it.observed
			} else {
				s.since, observed = time.Now(), true
			}
		}
		items[i].observed = observed
		items[i].status, items[i].activity, items[i].elapsed, items[i].since = s.status, s.detail, s.elapsed, s.since
		items[i].bound, items[i].boundNote, items[i].stale, items[i].staleFor = s.bound, s.note, s.stale, s.staleFor
		items[i].subs = s.subs
		if s.model != "" {
			items[i].model = s.model // the model in use now, over the one the tab was opened with
		}
	}
}

// tmuxMenuOpen launches the popup (the --menu bind target), centered, display-popup's default.
func tmuxMenuOpen() error {
	return runScreens(screenSessions)
}

// menuPopupCommand is the ctrl-\ menu's display-popup, the launcher's size like All sessions, Jobs
// and Loops, so moving between the four does not resize the window.
func menuPopupCommand(self string, cols, rows int) []string {
	w, h := launcherPopupSize(cols, rows)
	return []string{"display-popup", "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h),
		"-T", "#[align=centre fg=" + tmuxTheme().Focus + ",bold] ☎ partyline ", self, "tmux", "--menu-tui"}
}

// tmuxMenuTUI runs inside the popup: the Bubble Tea menu (tmux_menu_model.go), then whatever the
// pick asked for, once the terminal is restored.
func tmuxMenuTUI(boundaries bool) error {
	items := tmuxMenuItems()
	// origin = where the human was when the menu opened. Selection starts there; arrowing onto
	// another session row PREVIEWS it (the ribbon and the pane follow the menu); esc returns to
	// origin. That is the old bar selector's contract.
	origin := ""
	if out, err := tmuxCmd("display-message", "-p", "-t", tmuxSessionName, "#{pane_id}").Output(); err == nil {
		origin = strings.TrimSpace(string(out))
	}
	preview := newMenuPreviewer(func(id string) { _ = tmuxFocus(id) })
	act := menuActions{
		focus:  preview.focus,
		goBack: func(id string) { _ = tmuxFocus(id) },
		pick:   func(it tmuxMenuItem) error { return menuPick(it, origin) },
		rename: renameMenuSession,
		phone:  menuPhoneAccess,
		// The task box at the bottom of Sessions (tmux_menu_dispatch.go).
		dispatch: menuDispatchActions(),
	}
	menu := newMenuModel(items, origin, act).withBoundaries(boundaryActions())
	menu.chrome = screenChromeHere()
	menu.webAddr = menuWebAddress()
	if boundaries { // D: the same program, on its Boundaries screen (tmux_menu_bound_home.go)
		menu = menu.openHome()
	}
	final, err := tea.NewProgram(menu).Run()
	preview.close() // the last preview lands before anything the pick does
	if err != nil {
		return err
	}
	m, ok := final.(menuModel)
	if !ok {
		return nil
	}
	if m.after != nil {
		if err := m.after(); err != nil {
			return err
		}
	}
	return m.chrome.leave()
}

// tmuxSay puts a short message on the status line.
func tmuxSay(msg string) { _ = tmuxCmd("display-message", msg).Run() }

// menuPick does what a picked row asks, after the menu has closed.
func menuPick(it tmuxMenuItem, origin string) error {
	if it.paneID != "" && len(it.run) == 0 {
		return tmuxFocus(it.paneID)
	}
	if it.merge || it.brk {
		return tmuxRearrange(it, origin)
	}
	run := it.run
	switch it.target { // act on what's highlighted NOW — the selection moved the window
	case 'l':
		// "<session>:" — tmux 3.8 reads a bare session name as its window 0 and refuses
		// ("index 0 in use"); the colon asks for the next free index on every version.
		run = []string{"new-window", "-t", tmuxSessionName + ":"}
	case 'w', 'p':
		format := "#{window_id}"
		if it.target == 'p' {
			format = "#{pane_id}"
		}
		out, err := tmuxCmd("display-message", "-p", "-t", tmuxSessionName, format).Output()
		if err != nil {
			return nil
		}
		run = append(append([]string{}, run...), strings.TrimSpace(string(out)))
	}
	// The window this acted on, read BEFORE the command: killing the active pane can move the
	// active window, so asking afterwards names the wrong one.
	win := ""
	if it.rename {
		if out, err := tmuxCmd("display-message", "-p", "-t", tmuxSessionName, "#{window_id}").Output(); err == nil {
			win = strings.TrimSpace(string(out))
		}
	}
	closePane := func() error {
		out, err := tmuxCmd(run...).CombinedOutput()
		if err != nil {
			// surface the failure on the status line instead of dying — a non-zero exit here becomes
			// run-shell's black error page over the whole screen
			_ = tmuxCmd("display-message", strings.TrimSpace(it.label+": "+firstLineOf(string(out)))).Run()
		}
		return err
	}
	if it.stops && it.target == 'p' { // x: what the session started stops once it has closed
		if results, err := procCloseSession(run[len(run)-1], closePane); err == nil && len(results) > 0 {
			tmuxSay(procFreed(results))
		}
	} else {
		_ = closePane()
	}
	if win != "" {
		tmuxRenameForPanes(win)
	}
	return nil
}

func menuSummary(items []tmuxMenuItem) string {
	working, waiting := 0, 0
	for _, it := range items {
		switch it.status {
		case "active":
			working++
		case "waiting":
			waiting++
		}
	}
	var counts []string
	if working > 0 {
		counts = append(counts, fmt.Sprintf("%d working", working))
	}
	if waiting > 0 {
		counts = append(counts, fmt.Sprintf("%d needs you", waiting))
	}
	return strings.Join(counts, " · ")
}

// menuWindow is the slice of items to draw, keeping the selection on screen. rows <= 0 means the
// height is unknown, in which case everything is drawn — the old behaviour.
func menuWindow(items []tmuxMenuItem, sel, rows int) (int, int) {
	body := rows - 3 // the hint line, its blank, and the popup border
	if rows <= 0 || body >= len(items) || body < 1 {
		return 0, len(items)
	}
	start := sel - body/2
	if start < 0 {
		start = 0
	}
	if start+body > len(items) {
		start = len(items) - body
	}
	return start, start + body
}

// sessionMenuPopup composes the display-popup invocation for one per-session menu: the same
// cg modal UIs the built-in mux shows, run inside a centered popup against the highlighted
// window (the ctrl-\ menu's live preview means highlighted == active when this fires).
func sessionMenuPopup(self, which, title string) []string {
	return []string{"display-popup", "-E", "-w", "76", "-h", "26",
		"-T", "#[align=centre fg=" + tmuxTheme().Focus + ",bold] ☎ " + title + " ",
		self, "tmux", "--session-menu", which}
}

// gatePopup is the approval popup's display-popup command.
func gatePopup(self string) []string {
	w, h := gatePopupSize(tmuxClientSize())
	return []string{"display-popup", "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-T", " approvals ", self, "loop", "gate"}
}

// gatePopupSize is the popup's size on a client of cols x rows: 96x30, or the client less a
// border where it is smaller. tmux refuses a popup larger than its client ("height too large")
// and shows nothing, so a fixed 96x30 never opened in a terminal under 30 rows, and no floor
// may make it larger than the client either.
func gatePopupSize(cols, rows int) (int, int) {
	w, h := 96, 30
	if cols > 0 {
		w = min(w, cols-2)
	}
	if rows > 0 {
		h = min(h, rows-2)
	}
	return max(w, 1), max(h, 1)
}

// tmuxClientSize is the current client's size, or 0, 0 when tmux cannot say.
func tmuxClientSize() (int, int) {
	out, err := tmuxCmd("display-message", "-p", "#{client_width} #{client_height}").Output()
	if err != nil {
		return 0, 0
	}
	var w, h int
	_, _ = fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &w, &h)
	return w, h
}

// loopsPopupCommand uses the launcher's client-clamped dimensions.
func loopsPopupCommand(self string, cols, rows int, contractorArgs ...string) []string {
	w, h := launcherPopupSize(cols, rows)
	args := []string{"display-popup", "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-T", "#[align=centre fg=" + tmuxTheme().Focus + ",bold] ☎ loops ", self, "loop", "tab"}
	if i := indexOfArg(contractorArgs, "--contractor"); i >= 0 {
		args = append(args, "--contractor")
		if i+1 < len(contractorArgs) && contractorID.MatchString(contractorArgs[i+1]) {
			args = append(args, contractorArgs[i+1])
		}
	}
	return args
}

// jobsPopupCommand uses the same client-clamped popup dimensions as Loops.
func jobsPopupCommand(self string, cols, rows int) []string {
	w, h := launcherPopupSize(cols, rows)
	return []string{"display-popup", "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h), "-T", "#[align=centre fg=" + tmuxTheme().Focus + ",bold] ☎ jobs ", self, "jobs", "tab"}
}

// tmuxRearrange handles the two items that move a session between windows rather than running a
// command against a target.
//
// Merge takes the session highlighted NOW and joins its pane into the window the human was in
// when the menu opened — "bring that one over here", which is why the destination is the origin
// and not the active window. tmux disposes of the source window once its last pane leaves.
//
// Break is the inverse, and the reason a merge is not a one-way door.
//
// Both save the workspace immediately. The detach hook would eventually catch the new layout,
// but a merge the human made and then lost to a crash would read as the feature not working.
func tmuxRearrange(it tmuxMenuItem, origin string) error {
	active, err := tmuxCmd("display-message", "-p", "-t", tmuxSessionName, "#{pane_id}\t#{window_id}").Output()
	if err != nil {
		return nil
	}
	pane, win, _ := strings.Cut(strings.TrimSpace(string(active)), "\t")
	originWin := origin
	if origin != "" {
		if out, err := tmuxCmd("display-message", "-p", "-t", origin, "#{window_id}").Output(); err == nil {
			originWin = strings.TrimSpace(string(out))
		}
	}
	say := func(msg string) error {
		_ = tmuxCmd("display-message", msg).Run()
		return nil
	}

	if it.brk {
		if tmuxPaneCount(pane) < 2 {
			return say("that session already has a window to itself")
		}
		// -s is the pane to break out; -t would name a DESTINATION window and break the current
		// pane into it instead, which silently moves the wrong session.
		if out, err := tmuxCmd("break-pane", "-s", pane).CombinedOutput(); err != nil {
			return say("move out: " + firstLineOf(string(out)))
		}
		// Both sides are renamed: the window left behind drops back to a single name, and the pane
		// that moved out takes its own. Renaming only one leaves a composite tab describing a pair
		// that no longer exists.
		tmuxRenameForPanes(win)
		if out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{window_id}").Output(); err == nil {
			tmuxRenameForPanes(strings.TrimSpace(string(out)))
		}
		tmuxSaveWorkspace()
		return nil
	}

	if originWin == "" || pane == origin {
		return say("arrow onto the session you want beside this one, then press |")
	}
	// -b puts the arriving session on the LEFT of the one you were in, matching the order the
	// menu showed them in — the highlighted row sat above the row you came from.
	if out, err := tmuxCmd("join-pane", "-b", "-h", "-s", pane, "-t", originWin).CombinedOutput(); err != nil {
		return say("merge: " + firstLineOf(string(out)))
	}
	// The tab now holds two sessions, so it is named for both. Without this the ribbon kept the
	// name of whoever opened the window and the arriving session was invisible on it.
	tmuxRenameForPanes(originWin)
	_ = tmuxFocus(pane)
	tmuxSaveWorkspace()
	return nil
}

// sessionPopupTitles is what each per-session popup is called. Here rather than at the call site
// so the menu item carries only the key, and the title cannot drift from the thing it opens.
var sessionPopupTitles = map[string]string{
	"n": "New / Run", "N": "New AI Session",
	"w": "Worktree", "g": "Keep-going",
}

// tmuxSessionPopup opens one of the per-session menus as its own popup.
//
// IT MUST NOT BE CALLED FROM INSIDE THE MENU. The menu is itself a popup, and a popup cannot
// reliably open a popup: `display-popup` needs a current client, and a plain tmux subprocess
// launched from inside one does not have it — the error is "no current client", and the menu
// swallows it into a status-line flash nobody reads. Every item that opens a popup therefore goes
// through `run-shell -b`, which lets the menu's popup close and hands the work back to the server
// with a client in hand. That is exactly how ctrl-\ opens the menu in the first place.
func tmuxSessionPopup(which string) error {
	title := sessionPopupTitles[which]
	if title == "" {
		title = "partyline"
	}
	return tmuxCmd(sessionMenuPopup(selfExe(), which, title)...).Run()
}

// tmuxCommandItems is the fixed half of the ctrl-\ menu: every command row, in order.
// Split out from the session rows above it so `ptln help` renders the SAME list rather than a
// hand-copied one — a hand-copied key table drifted from this menu more than once.
func tmuxCommandItems(self string) []tmuxMenuItem {
	return []tmuxMenuItem{
		tmuxMenuItem{sep: true, label: "start and open"},
		// `n` opens the New/Run menu, which ASKS for the engine and the permission mode — the
		// same flow `ptln new` uses. It used to call --new directly, which launched whatever
		// quickNewEngine() returned: claude, unless PARTYLINE_ENGINE happened to be exported
		// before tmux started. So the menu decided silently, and starting a codex session meant
		// leaving the menu, setting an env var and relaunching. The picker was already built and
		// simply was not reachable from here.
		tmuxMenuItem{label: "new session — engine · permissions · worktree", key: "n", run: []string{"run-shell", "-b", self + " tmux --session-popup n"}},
		// N stays a one-keystroke launch for the case the picker exists to avoid asking about:
		// the engine you already use, with permissions off, right now.
		tmuxMenuItem{label: "new AI session — engine · permissions", key: "N", run: []string{"run-shell", "-b", self + " tmux --session-popup N"}},
		tmuxMenuItem{label: "shell window", key: "t", run: []string{"new-window", "-t"}, target: 'l'},
		tmuxMenuItem{label: "launcher (full browser)", key: "o", run: []string{"run-shell", "-b", self + " tmux --home"}},
		// The keyboard way to a contractor, for when a status chip cannot be clicked.
		tmuxMenuItem{label: "contractors — Loops Contractors tab", key: "k", run: []string{"run-shell", "-b", self + " tmux --loops-tab --contractor"}},
		// Who builds and reviews new batches, failover, the quality standard and disputes.
		tmuxMenuItem{label: "settings — who builds and reviews your loops", key: ",", run: []string{"run-shell", "-b", self + " tmux --settings-popup"}},
		// Pairing a phone: the app's install QR, then the pairing QR, in one private popup.
		tmuxMenuItem{label: "phone — install the remote app and pair it", key: "p", run: []string{"run-shell", "-b", self + " remote pair"}},
		// The relay behind it: deploy or update, the saved Cloudflare token.
		tmuxMenuItem{label: "relay — your phone relay: deploy, update, token", key: "r", run: []string{"run-shell", "-b", self + " tmux --relay-popup"}},
		// The approval popup for loops waiting on the person (UI plan step 2). run-shell -b, like
		// every row that opens a popup: the menu is itself a popup and cannot open another.
		tmuxMenuItem{label: "approve — loops waiting for you", key: "a", run: []string{"run-shell", "-b", self + " tmux --gate-popup"}},
		// The chat room as a popup; ctrl-t inside pins it as a tab.
		tmuxMenuItem{label: "chat — the room your sessions share", key: "c", run: []string{"run-shell", "-b", self + " tmux --chat-popup"}},
		// Open after this menu popup closes.
		tmuxMenuItem{label: "loops — what needs you, then planned, in progress, in review, done", key: "l", run: []string{"run-shell", "-b", self + " tmux --loops-tab"}},
		tmuxMenuItem{label: "jobs — schedules and run history", key: "j", run: []string{"run-shell", "-b", self + " tmux --jobs-tab"}},
		tmuxMenuItem{label: "usage — tokens today and this week, by project, model and session", key: "u", run: []string{"run-shell", "-b", self + " tmux --usage-tab"}},
		// The web page, in the browser, with a fresh sign-in link: the watcher serves it
		// (web_server.go), and `ptln web` only mints the link and opens it. run-shell -b runs it
		// under the tmux server, so it outlives this popup, and if no watcher can serve the page it
		// serves it itself. Its output goes nowhere: run-shell would otherwise show it in a pane.
		tmuxMenuItem{label: menuWebPageLabel, key: menuWebPageKey, run: []string{"run-shell", "-b", self + " web >/dev/null 2>&1"}},
		tmuxMenuItem{sep: true, label: "the session's agent"},
		tmuxMenuItem{label: "fork to a git worktree", key: "w", run: []string{"run-shell", "-b", self + " tmux --session-popup w"}},
		tmuxMenuItem{label: "keep-going — auto-continue the agent", key: "g", run: []string{"run-shell", "-b", self + " tmux --session-popup g"}},
		tmuxMenuItem{sep: true, label: "panes"},
		// -e: leave copy-mode automatically on reaching the bottom, the same way the wheel does.
		// Without it a pane entered from here stayed in copy-mode until someone pressed Esc —
		// and a pane in copy-mode SWALLOWS INPUT, so pasting into the agent silently did nothing
		// while copying out kept working. Nothing on screen said why.
		tmuxMenuItem{label: "scroll the highlighted session", key: "[", run: []string{"copy-mode", "-e", "-t"}, target: 'p'},
		// `|` JOINS TWO LIVE SESSIONS. It used to be split-window, which opens a fresh shell
		// beside the current pane — so the obvious key for "put these two side by side" was the
		// one key that could not do it, and the only key that could was labelled "merge". Both
		// the reporter and the man page expected | to pair two sessions; it now does.
		//
		// Arrow onto the other session first: the pane you were in when the menu opened stays
		// the destination, and the highlighted one moves in beside it.
		tmuxMenuItem{label: "split — bring the highlighted session in beside this one", key: "|", alt: "+", merge: true},
		tmuxMenuItem{label: "unsplit — move it back to its own tab", key: "-", brk: true},
		tmuxMenuItem{label: "shell pane beside this one", key: "\\", run: []string{"split-window", "-h", "-t"}, target: 'p'},
		tmuxMenuItem{label: "close the highlighted session", key: "x", confirm: true, rename: true, stops: true, run: []string{"kill-pane", "-t"}, target: 'p'},
		tmuxMenuItem{sep: true, label: "leave"},
		tmuxMenuItem{label: "detach — everything keeps running", key: "q", run: []string{"detach-client", "-s", tmuxSessionName}},
		// The update-friendly exit: q leaves every engine alive (so nothing can self-update);
		// this one saves the workspace and stops them ALL — sessions and run windows alike —
		// and `ptln tmux --resume` reopens each conversation afterwards. Confirmed because it
		// interrupts anything mid-flight.
		tmuxMenuItem{label: "quit all — close every session (resume: ptln --resume)", key: "Q", confirm: true,
			run: []string{"run-shell", self + " tmux --quit"}},
	}
}

// The Commands entry that opens the web page, and the key the line under the heading names. ⇧W is
// free on every screen: Sessions and Commands, All sessions (w is its docs), Jobs (w is a run's
// worktree), Loops, Usage and Boundaries.
const (
	menuWebPageKey   = "W"
	menuWebPageLabel = "web page — usage, loops and boundaries in your browser"
)

// menuWebAddress is where the web page is served, for the line under the heading: read from the
// server's record, with no request made; or, when its port is taken by another program, that and
// how to choose another; "" when neither.
var menuWebAddress = func() string {
	if r, ok := readLocalPageRecord(); ok && syscall.Kill(r.PID, 0) == nil {
		return "127.0.0.1:" + r.Port
	}
	if p := webPortBlocked(); p != 0 {
		return fmt.Sprintf("port %d is taken by another program · ptln web --port N", p)
	}
	return ""
}

// shellPaneLabel names a pane that carries no partyline session, using whatever it is running.
// "shell" alone would be wrong for a pane someone left a build or a pager in.
func shellPaneLabel(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "shell"
	}
	switch cmd {
	case "zsh", "bash", "sh", "fish":
		return "shell"
	}
	return cmd
}

// paneRef is a session's tab as the boundary commands name it: the window index, with .n when the
// window holds more than one session, n counted from 1 in list order.
func paneRef(idx string, panes int, nth map[string]int) string {
	nth[idx]++
	if panes < 2 {
		return idx
	}
	return idx + "." + strconv.Itoa(nth[idx])
}

// rowRef is a row's paneRef, or its window index where none was recorded.
func rowRef(it tmuxMenuItem) string {
	if it.ref != "" {
		return it.ref
	}
	return it.num
}
