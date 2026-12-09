package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
)

// `ptln usage --web`: the usage page on the local Partyline page server (localpage.go). Its API is
// read-only JSON over the index, the same report as `ptln usage --json`, with the command's
// settings as query parameters. The one request that changes anything asks Partyline to switch to
// a session.

// usageOpen shows the address to the person. The Partyline viewer window (ptln-show) loads local
// files with scripts off and blocks every http request, so it cannot show a served page: the
// address opens in the default browser on every system.
var usageOpen = openBrowser

func usageWebMain(out io.Writer, open, board bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return usageWebRunAt(ctx, out, open, board)
}

func usageWebRun(ctx context.Context, out io.Writer, open bool) error {
	return usageWebRunAt(ctx, out, open, false)
}

// usageWebRunAt serves the page, or reuses a running server, and opens it on usage or, with
// board, on the Loops board.
func usageWebRunAt(ctx context.Context, out io.Writer, open, board bool) error {
	what, to := "Usage page", ""
	if board {
		what, to = "Loops board", "&to=board"
	}
	// A server is already running: no second one. Its page gets a fresh one-time address.
	if port, ok := liveLocalPage(); ok {
		token, err := mintLocalPageToken()
		if err != nil {
			return err
		}
		address := "http://127.0.0.1:" + port + "/?token=" + token + to
		fmt.Fprintf(out, "%s: %s\n", what, address)
		fmt.Fprintf(out, "The page is already being served on this machine; that address works once, for %s.\n", localPageTokenLife)
		if open {
			usageOpen(address)
		}
		return nil
	}
	page, err := newUsagePage()
	if err != nil {
		return err
	}
	forget, err := page.record()
	if err != nil {
		return err
	}
	defer forget()
	address := page.address() + to
	fmt.Fprintf(out, "%s: %s\n", what, address)
	fmt.Fprintf(out, "Served from this machine only, to whoever opens that address first. It stops %s after you last used the page, or with ctrl-c.\n", localPageIdle)
	if open {
		usageOpen(address)
	}
	return page.serve(ctx)
}

// newUsagePage is the local page with usage's routes.
func newUsagePage() (*localPage, error) {
	page, err := newLocalPage()
	if err != nil {
		return nil, err
	}
	page.read("/api/usage", usageWebReport)
	page.read("/api/page", usageWebPage)
	page.change("/api/switch", usageWebSwitch)
	boardRoutes(page)
	return page, nil
}

// usageWebQuery reads the command's settings from a request's query parameters.
func usageWebQuery(w http.ResponseWriter, r *http.Request, allowed []string) (usageQuery, bool) {
	q := newUsageQuery()
	for name, values := range r.URL.Query() {
		if !slices.Contains(allowed, name) || len(values) != 1 {
			http.Error(w, fmt.Sprintf("unknown setting %q", name), http.StatusBadRequest)
			return q, false
		}
		if err := q.set(name, values[0]); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return q, false
		}
	}
	q.Now = usageNow()
	return q, true
}

// usageWebReport advances the index the way the command does and answers with the same report.
func usageWebReport(w http.ResponseWriter, r *http.Request) {
	q, ok := usageWebQuery(w, r, usageSettings)
	if !ok {
		return
	}
	rep, err := usageBuildReport(q)
	if err != nil {
		http.Error(w, "the usage index could not be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rep)
}

// usagePageViews are the reports the page draws, and usagePageFilters the dimensions it filters by.
var (
	usagePageViews   = []string{"day", "model", "project", "kind", "session"}
	usagePageFilters = []string{"account", "engine", "model", "project", "kind"}
)

// usagePageData is everything one refresh of the page needs.
type usagePageData struct {
	Reports map[string]usageReport `json:"reports"` // by what a row is; each is the command's report for that --by
	Options map[string][]string    `json:"options"` // the values each filter can take in this range
}

// usageWebPage answers a whole refresh in one request: the index is advanced once, and every view
// and every filter's list of values comes from that one reading.
func usageWebPage(w http.ResponseWriter, r *http.Request) {
	base, ok := usageWebQuery(w, r, append([]string{"since"}, usagePageFilters...))
	if !ok {
		return
	}
	var qs []usageQuery
	for _, by := range usagePageViews {
		q := base
		_ = q.set("by", by)
		qs = append(qs, q)
	}
	for _, by := range usagePageFilters {
		q := usageQuery{Days: base.Days, Now: base.Now} // unfiltered: every value there is to choose
		_ = q.set("by", by)
		qs = append(qs, q)
	}
	reps, err := usageBuildReports(qs)
	if err != nil {
		http.Error(w, "the usage index could not be read", http.StatusInternalServerError)
		return
	}
	data := usagePageData{Reports: map[string]usageReport{}, Options: map[string][]string{}}
	for i, by := range usagePageViews {
		data.Reports[by] = reps[i]
	}
	for i, by := range usagePageFilters {
		keys := []string{}
		for _, l := range reps[len(usagePageViews)+i].Rows {
			keys = append(keys, l.Key)
		}
		data.Options[by] = keys
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

var errUsageSessionNotOpen = errors.New("that session is not open in Partyline")

// usageSwitchSession does what picking the session's row in the ctrl-\ menu does.
var usageSwitchSession = func(engine, session string) error {
	for _, it := range tmuxMenuItems() {
		if it.paneID != "" && len(it.run) == 0 && (it.nativeID == session || it.sessKey == session) && (it.engine == "" || it.engine == engine) {
			return menuPick(it, "")
		}
	}
	return errUsageSessionNotOpen
}

func usageWebSwitch(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		Engine  string `json:"engine"`
		Session string `json:"session"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&ask); err != nil || ask.Session == "" {
		http.Error(w, "name the session to switch to", http.StatusBadRequest)
		return
	}
	switch err := usageSwitchSession(ask.Engine, ask.Session); {
	case errors.Is(err, errUsageSessionNotOpen):
		http.Error(w, err.Error()+". Open it from the session manager first.", http.StatusNotFound)
	case err != nil:
		http.Error(w, "Partyline could not switch to that session", http.StatusBadGateway)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
