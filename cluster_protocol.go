package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"partyline.sh/partyline/internal/cluster"
	"strings"
	"time"
)

type clusterPoll struct {
	BrowserReady bool            `json:"browser_ready,omitempty"`
	Health       *cluster.Health `json:"health,omitempty"`
	Version      string          `json:"version"`
	Available    *int64          `json:"availableBytes"`
	Eligible     []cluster.Spec  `json:"eligible"`
}
type clusterReply struct {
	Task *cluster.Task `json:"task"`
}
type clusterReceipt struct {
	Result cluster.Result     `json:"result"`
	Usage  cluster.Generation `json:"usage"`
}

var clusterClient = &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{IdleConnTimeout: time.Minute}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func clusterCall(ctx context.Context, c clusterConfig, path string, data, reply any) error {
	origin, err := clusterURL(c.URL)
	if err != nil {
		return err
	}
	body, err := json.Marshal(data)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := clusterClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusForbidden {
		return fmt.Errorf("coordinator %s: %w", path, cluster.ErrDenied)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("coordinator %s returned HTTP %d", path, res.StatusCode)
	}
	if reply != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(reply)
	}
	return nil
}
func (n clusterNode) protocol(db *cluster.Store, accounts ...*clusterAccountRelay) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost || r.Header.Get("Origin") != "" {
			http.Error(w, "refused", 403)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(token) != 64 {
			http.Error(w, "credential required", 401)
			return
		}
		worker := cluster.Fingerprint(token)
		if r.URL.Path == "/enroll" {
			var p struct{ Name, Invitation string }
			if !clusterDecode(w, r, &p) {
				return
			}
			if err := db.Enroll(p.Invitation, token, p.Name, time.Now()); err != nil {
				http.Error(w, "enrollment refused", 403)
				return
			}
			clusterJSON(w, struct{}{})
			return
		}
		if !db.Authorized(worker) {
			http.Error(w, "approved membership required", 403)
			return
		}
		switch r.URL.Path {
		case "/accounts/poll":
			if len(accounts) != 1 {
				http.NotFound(w, r)
				return
			}
			accounts[0].poll(w, r, worker)
		case "/poll":
			var input clusterPoll
			if !clusterDecode(w, r, &input) {
				return
			}
			if len(input.Version) > 64 || len(input.Eligible) > 256 || (input.Available != nil && *input.Available < 0) {
				http.Error(w, "invalid inventory", 400)
				return
			}
			defs, err := n.approvedJobs()
			if err != nil {
				http.Error(w, "job registry unavailable", 503)
				return
			}
			eligible := []cluster.Spec{}
			projects := []string{}
			seen := map[string]bool{}
			for _, spec := range input.Eligible {
				if cluster.IsLoop(spec.Job) && input.Available != nil && *input.Available >= loopMinFreeGB*1e9 {
					eligible = append(eligible, spec)
					continue
				}
				if current, ok := defs[spec.Job]; ok && current.spec == spec {
					project := current.row.Def.RepoID
					if !seen[project] {
						projects = append(projects, project)
						seen[project] = true
					}
					if input.Available != nil && *input.Available >= loopMinFreeGB*1e9 &&
						(current.row.Def.Job.Browser != "required" || input.BrowserReady) {
						eligible = append(eligible, spec)
					}
				}
			}
			if err := db.RecordHealth(worker, input.Health); err != nil {
				http.Error(w, "invalid worker health", 400)
				return
			}
			task, err := db.Poll(worker, input.Version, input.Available, projects, eligible, time.Now())
			if err != nil {
				http.Error(w, "claim unavailable", 409)
				return
			}
			clusterJSON(w, clusterReply{task})
		case "/index":
			var entries []cluster.IndexEntry
			if !clusterDecode(w, r, &entries) {
				return
			}
			if err := db.SyncIndex(worker, entries); err != nil {
				http.Error(w, "usage generation refused", 409)
				return
			}
			clusterJSON(w, struct{}{})
		case "/finish":
			var receipt clusterReceipt
			if !clusterDecode(w, r, &receipt) {
				return
			}
			if receipt.Usage.Source != receipt.Result.ID {
				http.Error(w, "source mismatch", 409)
				return
			}
			// Release ownership and acknowledge the metrics in a single transaction.
			if err := db.FinishReceipt(worker, receipt.Result, receipt.Usage); err != nil {
				http.Error(w, "receipt refused", 409)
				return
			}
			clusterJSON(w, struct{}{})
		default:
			http.NotFound(w, r)
		}
	})
}

var errClusterUncertain = errors.New("cluster assignment has an unresolved local start or delivery")
