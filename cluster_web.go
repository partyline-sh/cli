package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"partyline.sh/partyline/internal/cluster"
	"path/filepath"
	"time"
)

type clusterInventory struct {
	Dashboard   *dashboardSnapshot     `json:"dashboard,omitempty"`
	StorageRoot string                 `json:"storage_root,omitempty"`
	Role        string                 `json:"role"`
	Name        string                 `json:"name"`
	Machines    []cluster.Machine      `json:"machines"`
	Tasks       []cluster.Task         `json:"tasks"`
	Usage       []cluster.UsageSummary `json:"usage"`
}

func (n clusterNode) inventory() (clusterInventory, error) {
	role, err := n.role()
	name, _ := os.Hostname()
	v := clusterInventory{nil, os.Getenv("PARTYLINE_SERVICE_ROOT"), role, name, []cluster.Machine{}, []cluster.Task{}, []cluster.UsageSummary{}}
	if role == "worker" && err == nil {
		c, e := n.worker()
		if e != nil {
			return v, e
		}
		v.Name = c.Name
		var journal clusterJournal
		if e = readJobsJSON(filepath.Join(n.dir, "assignment.json"), &journal); e != nil {
			return v, e
		}
		if journal.Task.ID != "" {
			v.Tasks = append(v.Tasks, journal.Task)
		}
	}
	if err != nil || role != "coordinator" {
		return v, err
	}
	db, err := n.database()
	if err != nil {
		return v, err
	}
	defer db.Close()
	if v.Machines, err = db.Machines(time.Now()); err != nil {
		return v, err
	}
	if v.Tasks, err = db.Tasks(); err != nil {
		return v, err
	}
	v.Usage, err = db.Usage()
	return v, err
}
func clusterJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
func clusterDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request body", 400)
		return false
	}
	return true
}
func clusterRoutes(page *localPage) {
	clusterAccountRoutes(page)
	page.read("/api/machines/usage", clusterIndexedUsage)
	page.read("/api/machines", func(w http.ResponseWriter, r *http.Request) {
		n, err := localCluster()
		if err != nil {
			http.Error(w, "machine home unavailable", 500)
			return
		}
		v, err := n.inventory()
		if err != nil {
			http.Error(w, "machine inventory unavailable", 500)
			return
		}
		if r.URL.Query().Get("dashboard") == "1" {
			v.Dashboard = readDashboard(time.Now())
		}
		w.Header().Set("Cache-Control", "no-store")
		clusterJSON(w, v)
	})
	coordinator := func(w http.ResponseWriter, r *http.Request) (*cluster.Store, bool) {
		if _, _, login := page.cookieHeld(r); !page.machine || time.Since(login) > 15*time.Minute {
			http.Error(w, "Open a fresh ptln web link in a private window to manage workers.", 403)
			return nil, false
		}
		n, err := localCluster()
		if err != nil {
			http.Error(w, "machine home unavailable", 500)
			return nil, false
		}
		db, err := n.database()
		if err != nil {
			http.Error(w, "initialize the coordinator with ptln cluster init", 409)
			return nil, false
		}
		return db, true
	}
	page.change("/api/machines/invite", func(w http.ResponseWriter, r *http.Request) {
		db, ok := coordinator(w, r)
		if !ok {
			return
		}
		defer db.Close()
		inv, err := db.Invite(time.Now())
		if err != nil {
			http.Error(w, "invitation unavailable", 500)
			return
		}
		clusterJSON(w, inv)
	})
	page.change("/api/machines/action", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ ID, Action, Fingerprint string }
		if !clusterDecode(w, r, &input) {
			return
		}
		db, ok := coordinator(w, r)
		if !ok {
			return
		}
		defer db.Close()
		if err := db.Action(input.ID, input.Action, input.Fingerprint); err != nil {
			if errors.Is(err, cluster.ErrOwned) {
				http.Error(w, "machine is missing or has unresolved work", 409)
			} else {
				http.Error(w, "action refused", 409)
			}
			return
		}
		clusterJSON(w, struct{}{})
	})
}
