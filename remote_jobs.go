package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/remote"
)

// Export explicit display fields, never Result.Token, launch data, notification
// credentials, agent state, process arguments, or arbitrary filesystem paths.
type remoteJobRun struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Started   time.Time `json:"started"`
	Ended     time.Time `json:"ended"`
	Summary   string    `json:"summary"`
	Phase     string    `json:"phase"`
	Delivery  string    `json:"delivery"`
	Artifacts []string  `json:"artifacts"`
}
type remoteJobRow struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Repo        string        `json:"repo"`
	Description string        `json:"description"`
	Schedule    string        `json:"schedule"`
	TZ          string        `json:"tz"`
	Next        time.Time     `json:"next"`
	Approved    bool          `json:"approved"`
	Paused      bool          `json:"paused"`
	Problems    []string      `json:"problems"`
	Last        *remoteJobRun `json:"last,omitempty"`
	Active      *remoteJobRun `json:"active,omitempty"`
}

func remoteJobKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:12])
}
func remoteJobsReadRows() ([]jobRow, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	store, err := jobs.DefaultStore()
	if err != nil {
		return nil, err
	}
	a := newJobsActions(home, store, nil).(*localJobsActions)
	// Display must not recover supervisors, accept unknown runs, or write records.
	a.runner = nil
	a.viewOnly = true
	return a.Rows()
}
func remoteJobRunView(r jobs.Run) remoteJobRun {
	v := remoteJobRun{ID: r.ID, State: r.Label(), Started: r.Started, Ended: r.Ended, Delivery: r.DeliveryLabel(), Artifacts: []string{}}
	if len(r.Phases) > 0 {
		v.Phase = r.Phases[len(r.Phases)-1].Name
	}
	if r.Result != nil {
		v.Summary = r.Result.Summary
		for _, p := range r.Result.Artifacts {
			v.Artifacts = append(v.Artifacts, filepath.Base(p))
		}
	}
	if v.Summary == "" {
		v.Summary = r.Reason
	}
	return v
}
func remoteJobsSnapshot() (any, error) {
	rows, err := remoteJobsReadRows()
	if err != nil {
		return map[string]any{"rows": []remoteJobRow{}, "error": err.Error()}, nil
	}
	views, withheld := []remoteJobRow{}, remoteWithheld{}
	limited := false
	for i, r := range rows {
		if i == 100 {
			limited = true
			break
		}
		if withheld.repo(r.Repo) {
			continue // a job of a repository in a data boundary
		}
		v := remoteJobRow{ID: remoteJobKey(r.Def.ID()), Name: r.Def.Job.Name, Repo: filepath.Base(r.Repo), Description: r.Def.Job.Description, Schedule: r.Trigger, TZ: r.Def.Coordination.TZ, Next: r.Next, Approved: r.Approved, Paused: r.Paused, Problems: r.Problems}
		if r.Last != nil {
			x := remoteJobRunView(*r.Last)
			v.Last = &x
		}
		if r.Active != nil {
			x := remoteJobRunView(*r.Active)
			v.Active = &x
		}
		views = append(views, v)
		encoded, _ := json.Marshal(views)
		if len(encoded) > 192<<10 {
			views = views[:len(views)-1]
			limited = true
			break
		}
	}
	return map[string]any{"rows": views, "limited": limited, "receivedAt": time.Now().UTC()}, nil
}
func remoteJobsDetail(m remote.Message) (string, string, any) {
	var req struct {
		Run      string `json:"run"`
		Artifact *int   `json:"artifact"`
	}
	raw, _ := json.Marshal(m.Data)
	if len(raw) > 1024 || json.Unmarshal(raw, &req) != nil {
		return "refused", "invalid job read request", nil
	}
	rows, err := remoteJobsReadRows()
	if err != nil {
		return "refused", err.Error(), nil
	}
	for _, row := range rows {
		if remoteJobKey(row.Def.ID()) != m.Pane {
			continue
		}
		if err := remoteBoundaryRefusal("jobs_detail", row.Def.ID(), row.Repo); err != nil {
			return "refused", remoteLogRefusal("jobs", err).Error(), nil
		}
		if req.Artifact == nil {
			runs := []remoteJobRun{}
			for _, r := range row.History[:min(20, len(row.History))] {
				runs = append(runs, remoteJobRunView(r))
			}
			return "ok", "", map[string]any{"runs": runs, "more": len(row.History) > 20}
		}
		for _, r := range row.History {
			if r.ID != req.Run {
				continue
			}
			if r.Result == nil || *req.Artifact < 0 || *req.Artifact >= len(r.Result.Artifacts) {
				return "refused", "artifact unavailable", nil
			}
			store, _ := jobs.DefaultStore()
			stored, e := store.Get(row.Def.ID(), req.Run)
			if e != nil || stored.ID != req.Run || stored.JobID != row.Def.ID() {
				return "refused", "run record unavailable", nil
			}
			r = stored
			root := filepath.Join(store.Dir(r.JobID, r.ID), "artifacts")
			path := r.Result.Artifacts[*req.Artifact]
			rel, e := filepath.Rel(root, path)
			if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) || filepath.Dir(rel) != "." {
				return "refused", "artifact outside the stored run", nil
			}
			rootFD, e := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if e != nil {
				return "refused", "artifact directory unavailable", nil
			}
			defer unix.Close(rootFD)
			fd, e := unix.Openat(rootFD, rel, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			var f *os.File
			if e == nil {
				f = os.NewFile(uintptr(fd), path)
			}
			if e != nil {
				return "refused", "artifact unavailable", nil
			}
			defer f.Close()
			info, e := f.Stat()
			if e != nil || !info.Mode().IsRegular() {
				return "refused", "artifact must be a regular file", nil
			}
			content, e := io.ReadAll(io.LimitReader(f, 65537))
			if e != nil || len(content) > 65536 || !utf8.Valid(content) {
				return "refused", "this artifact is too large or is not text; view it on the computer", nil
			}
			return "ok", "", map[string]any{"name": filepath.Base(path), "content": string(content)}
		}
		return "refused", "run unavailable", nil
	}
	return "refused", errors.New("job unavailable; refresh the list").Error(), nil
}
