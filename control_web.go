package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"partyline.sh/partyline/internal/cluster"
	"partyline.sh/partyline/internal/jobs"
)

func controlRoutes(p *localPage) {
	for _, path := range []string{"/overview", "/jobs", "/machines", "/settings", "/previews", "/sessions", "/sessions/left"} {
		p.read(path, func(w http.ResponseWriter, r *http.Request) { r.URL.Path = "/control.html"; p.static.ServeHTTP(w, r) })
	}
	p.change("/api/machines/pair", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ URL, Name, Invitation string }
		if !controlInput(w, r, &req) {
			return
		}
		if _, _, login := p.cookieHeld(r); !p.machine || time.Since(login) > 15*time.Minute {
			http.Error(w, "Open a fresh ptln web link on the worker to pair it.", 403)
			return
		}
		if len(req.Invitation) > 240 || strings.TrimSpace(req.Invitation) == "" || strings.ContainsAny(req.Invitation, "\r\n") {
			http.Error(w, "Enter the one-time invitation", 400)
			return
		}
		node, err := localCluster()
		if err != nil || node.cli(r.Context(), []string{"pair", req.URL, req.Name}, strings.NewReader(req.Invitation+"\n"), io.Discard) != nil {
			http.Error(w, "Pairing failed. Check the address, invitation and worker name.", 409)
			return
		}
		c, err := node.worker()
		if err != nil {
			http.Error(w, "Could not confirm pairing", 503)
			return
		}
		controlJSON(w, map[string]string{"fingerprint": cluster.Fingerprint(c.Token)})
	})
	p.change("/api/machines/init", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Confirm bool }
		if !controlInput(w, r, &req) {
			return
		}
		if _, _, login := p.cookieHeld(r); !req.Confirm || !p.machine || time.Since(login) > 15*time.Minute {
			http.Error(w, "Open a fresh ptln web link to set up the coordinator.", 403)
			return
		}
		node, err := localCluster()
		if err != nil || node.cli(r.Context(), []string{"init"}, http.NoBody, io.Discard) != nil {
			http.Error(w, "Could not initialize this coordinator.", 409)
			return
		}
		controlJSON(w, map[string]string{"role": "coordinator"})
	})
	p.read("/api/jobs", controlJobs)
	p.read("/api/overview", controlOverview)
	loopDecideRoutes(p)
	procWebRoutes(p) // what sessions started (proc_web.go)
}

func controlJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
func controlInput(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", 400)
		return false
	}
	return true
}
func controlHost() string {
	name, _ := os.Hostname()
	if name == "" {
		return "This machine"
	}
	return name
}
func controlTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
func controlJobStatus(row jobRow) string {
	switch {
	case row.Active != nil:
		return row.Active.Label()
	case len(row.Problems) > 0:
		return "Configuration error"
	case row.Paused:
		return "Paused"
	case !row.Approved:
		return "Approval needed"
	case row.Last != nil:
		return row.Last.Label()
	}
	return "Scheduled"
}
func controlJob(row jobRow, host string) map[string]any {
	runs := []map[string]string{}
	seen := map[string]bool{}
	add := func(r *jobs.Run) {
		if r == nil || seen[r.ID] || len(runs) >= 12 {
			return
		}
		seen[r.ID] = true
		runs = append(runs, map[string]string{"id": r.ID, "status": r.Label(), "started_at": controlTime(r.Started), "finished_at": controlTime(r.Ended), "delivery": r.DeliveryLabel()})
	}
	add(row.Active)
	add(row.Last)
	for _, run := range row.History[:min(len(row.History), 12)] {
		add(&run)
	}
	approval := "Required"
	if row.Approved {
		approval = "Approved"
	}
	last, delivery := "", ""
	if row.Last != nil {
		last = controlTime(row.Last.Started)
		delivery = row.Last.DeliveryLabel()
	}
	return map[string]any{"id": remoteJobKey(row.Def.ID()), "name": row.Def.Job.Name, "status": controlJobStatus(row), "schedule": row.Trigger, "timezone": row.Def.Coordination.TZ, "next_run": controlTime(row.Next), "last_run": last, "approval": approval, "delivery": delivery, "worker": host, "runs": runs}
}

var controlJobRows = remoteJobsReadRows

func controlJobs(w http.ResponseWriter, _ *http.Request) {
	rows, err := controlJobRows()
	if err != nil {
		http.Error(w, "Could not load jobs", 503)
		return
	}
	host := controlHost()
	list := []map[string]any{}
	for _, row := range rows {
		list = append(list, controlJob(row, host))
	}
	controlJSON(w, map[string]any{"dashboard": readDashboard(time.Now()), "host": host, "updated_at": controlTime(time.Now()), "jobs": list})
}

type workItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Host    string `json:"host"`
	Phase   string `json:"phase"`
	Reason  string `json:"reason"`
	Started string `json:"started_at"`
	Ended   string `json:"finished_at"`
	Href    string `json:"href"`
}

func controlOverview(w http.ResponseWriter, _ *http.Request) {
	now, host := time.Now(), controlHost()
	attention, running, recent := []workItem{}, []workItem{}, []workItem{}
	if entries, err := previewStore(nil); err == nil {
		for _, v := range entries {
			if v.Status == "pending" {
				attention = append(attention, workItem{ID: v.ID, Title: v.Title, Kind: "Preview", Host: host, Phase: "Awaiting reply", Started: controlTime(v.Created), Href: "/previews?preview=" + v.ID})
			}
		}
	} else {
		attention = append(attention, workItem{Kind: "Previews", Title: "Could not load pending replies", Href: "/previews"})
	}
	if node, err := localCluster(); err == nil {
		if inv, err := node.inventory(); err == nil {
			names := map[string]string{}
			for _, m := range inv.Machines {
				names[m.ID] = m.Name
			}
			for _, task := range inv.Tasks {
				item := workItem{ID: task.ID, Title: task.Job, Kind: "Assignment", Host: names[task.Worker], Phase: task.State, Href: "/machines", Reason: "Scheduled for " + controlTime(task.Slot)}
				if task.Delivery == "failed" || task.Delivery == "partial" || task.Delivery == "unknown" {
					item.Reason = "Delivery " + task.Delivery + ". Check the worker before retrying."
					if now.Sub(task.Slot) < 24*time.Hour {
						attention = append(attention, item)
					}
					continue
				}
				switch task.State {
				case "assigned":
					running = append(running, item)
				case "failed", "unknown", "timed-out", "missed":
					if now.Sub(task.Slot) < 24*time.Hour {
						attention = append(attention, item)
					}
				}
			}
		} else {
			attention = append(attention, workItem{Kind: "Machines", Title: "Could not load coordinator assignments", Href: "/machines"})
		}
	}
	for _, r := range boardRows(now) {
		if r.RunID == "" {
			continue
		}
		phase, kind, outcome := boardStatus(r)
		item := workItem{ID: r.RunID, Title: r.Title, Kind: "Loop", Host: host, Phase: phase, Reason: strings.TrimSpace(r.Batch + " " + r.Detail), Href: "/board"}
		if run, err := loadLoopRun(r.RunID); err == nil {
			item.Started = controlTime(run.Created)
		}
		switch {
		case r.Section == tabNeedsYou || r.State == loopPaused || outcome == "failed" || kind == "fail":
			attention = append(attention, item)
		case r.Section == tabDone:
			item.Ended = controlTime(r.at)
			recent = append(recent, item)
		case r.Section == tabInProgress || r.Section == tabInReview:
			running = append(running, item)
		}
	}
	rows, err := controlJobRows()
	if err != nil {
		http.Error(w, "Could not load jobs", 503)
		return
	}
	for _, row := range rows {
		id := remoteJobKey(row.Def.ID())
		item := workItem{ID: id, Title: row.Def.Job.Name, Kind: "Job", Host: host, Phase: controlJobStatus(row), Href: "/jobs?job=" + id}
		if row.Active != nil {
			item.Started = controlTime(row.Active.Started)
			running = append(running, item)
			continue
		}
		if row.Last != nil {
			item.Started = controlTime(row.Last.Started)
			item.Ended = controlTime(row.Last.Ended)
			item.Reason = "Delivery · " + row.Last.DeliveryLabel()
		}
		switch {
		case len(row.Problems) > 0 || !row.Approved && !row.Paused:
			attention = append(attention, item)
		case row.Last == nil:
			continue
		case row.Last.DeliveryLabel() == "failed" || row.Last.DeliveryLabel() == "partial" || row.Last.DeliveryLabel() == "unknown":
			item.Reason = "Delivery " + row.Last.DeliveryLabel() + ". Check delivery history before retrying."
			attention = append(attention, item)
		case row.Last.State != jobs.Succeeded && !row.Paused:
			attention = append(attention, item)
		default:
			recent = append(recent, item)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Ended > recent[j].Ended })
	controlJSON(w, map[string]any{"dashboard": readDashboard(time.Now()), "host": host, "updated_at": controlTime(now), "attention": attention, "running": running, "recent": recent[:min(len(recent), 5)]})
}

func workerHealth() *cluster.Health {
	s, err := loadSettings()
	if err != nil || !s.ShareWorkerHealth {
		return nil
	}
	h := &cluster.Health{}
	for _, run := range loopRuns() {
		if !run.live() || boundaryOff("reporting a loop count", "worker health", run.Repo) != nil {
			continue
		}
		h.Live++
		if run.State == loopPaused {
			h.Paused++
		}
	}
	var disk storageHealth
	if readJobsJSON(sweepReportPath(), &disk) == nil && disk.Last != "" {
		h.CleanupFailures = &disk.Failed
	}
	var scratch storageHealth
	if readJobsJSON(scratchHealthPath(), &scratch) == nil && scratch.Last != "" {
		if h.CleanupFailures == nil {
			h.CleanupFailures = new(int)
		}
		*h.CleanupFailures += scratch.Failed
	}
	var browser browserHealth
	if readJobsJSON(filepath.Join(stateDir(), "browser-health.json"), &browser) == nil && (browser.State == "ready" || browser.State == "unavailable") {
		if checked, err := time.Parse(time.RFC3339, browser.Checked); err == nil {
			h.Browser = browser.State
			h.BrowserAt = &checked
		}
	}
	return h
}
