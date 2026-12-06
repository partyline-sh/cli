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

func usageWebMain(out io.Writer, open bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return usageWebRun(ctx, out, open)
}

func usageWebRun(ctx context.Context, out io.Writer, open bool) error {
	page, err := newUsagePage()
	if err != nil {
		return err
	}
	address := page.address()
	fmt.Fprintf(out, "Usage page: %s\n", address)
	fmt.Fprintf(out, "Served from this machine only, to whoever opens that address first. It stops after %s without a request, or with ctrl-c.\n", localPageIdle)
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
	page.change("/api/switch", usageWebSwitch)
	return page, nil
}

// usageWebReport advances the index the way the command does and answers with the same report.
func usageWebReport(w http.ResponseWriter, r *http.Request) {
	q := newUsageQuery()
	for name, values := range r.URL.Query() {
		if !slices.Contains(usageSettings, name) || len(values) != 1 {
			http.Error(w, fmt.Sprintf("unknown setting %q", name), http.StatusBadRequest)
			return
		}
		if err := q.set(name, values[0]); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	q.Now = usageNow()
	rep, err := usageBuildReport(q)
	if err != nil {
		http.Error(w, "the usage index could not be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rep)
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
