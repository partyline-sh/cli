package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"gopkg.in/yaml.v3"
	"partyline.sh/partyline/internal/jobs"
)

type jobRow struct {
	Repo         string
	Def          jobs.Definition
	Problems     []string
	Trigger      string
	Next         time.Time
	Approved     bool
	Paused       bool
	Last         *jobs.Run
	Active       *jobs.Run
	History      []jobs.Run
	Activity     []jobs.Activity
	Briefing     []string
	ApprovalHash string
	Deadline     time.Time // Active's own launch deadline (launch.json); zero when unread
}

type jobsActions interface {
	Rows() ([]jobRow, error)
	Save(repo string, j jobs.Job, f jobs.Coordination, reviewedDiff ...string) error
	Delete(repo, name string, reviewedDiff ...string) error
	SetPaused(jobID string, paused bool) error
	Approve(d jobs.Definition) error
	Revoke(jobID string) error
	History(jobID string) ([]jobs.Run, error)
	RunsPage(before *jobs.Run, limit int) ([]jobs.Run, bool, error)
	Runner() jobs.Runner
	// RegisterRepo registers the repository containing dir when it has .partyline/jobs.yaml, so
	// jobs that arrived through git are picked up. It never approves anything.
	RegisterRepo(dir string) (bool, error)
}

type localJobsActions struct {
	viewOnly  bool
	dir       string
	store     jobs.Store
	runner    jobs.Runner
	approvals *fileJobsApprovals
}

func newJobsActions(home string, store jobs.Store, runner jobs.Runner) jobsActions {
	dir := filepath.Join(home, ".partyline", "jobs")
	if runner == nil {
		runner = newLocalJobsRunner(home, store)
	}
	return &localJobsActions{dir: dir, store: store, runner: runner, approvals: &fileJobsApprovals{path: filepath.Join(dir, "approved.json")}}
}

// Separate lock files survive atomic replacement of the data files. CLI and UI
// processes must serialize read/modify/write operations, including registration.
func withJobsFileLock(path string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return fn()
}

func writeJobsAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".jobs-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func readJobsJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
func writeJobsJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeJobsAtomic(path, b)
}

type fileJobsApprovals struct{ path string }

var _ jobs.Approvals = (*fileJobsApprovals)(nil)

func (a *fileJobsApprovals) hashes() (map[string]string, error) {
	m := map[string]string{}
	err := readJobsJSON(a.path, &m)
	if m == nil {
		m = map[string]string{}
	}
	return m, err
}
func (a *fileJobsApprovals) Approved(d jobs.Definition) bool {
	m, err := a.hashes()
	return err == nil && m[d.ID()] == d.Hash()
}
func (a *fileJobsApprovals) Approve(d jobs.Definition) error {
	return a.change(d.ID(), d.Hash())
}
func (a *fileJobsApprovals) Revoke(id string) error { return a.change(id, "") }
func (a *fileJobsApprovals) change(id, hash string) error {
	return withJobsFileLock(a.path+".lock", func() error {
		m, err := a.hashes()
		if err != nil {
			return err
		}
		if hash == "" {
			delete(m, id)
		} else {
			m[id] = hash
		}
		return writeJobsJSON(a.path, m)
	})
}
func (a *localJobsActions) Runner() jobs.Runner { return a.runner }
func (a *localJobsActions) History(id string) ([]jobs.Run, error) {
	if a.viewOnly {
		return a.store.PeekList(id)
	}
	// The durable runner recovers orphaned records before the Jobs view reads them.
	if runner, ok := a.runner.(*localJobsRunner); ok {
		return runner.List(id)
	}
	return a.store.List(id)
}
func (a *localJobsActions) Approve(d jobs.Definition) error {
	if d.Coordination.Mode == jobs.ModeCoordinated {
		// A dedicated coordinator approves the exact definition without requiring a local engine.
		// Workers independently check their engine, boundary and approval at launch.
		if err := clusterJobPolicy(d); err != nil {
			return err
		}
	} else if a.runner != nil {
		if err := a.runner.Check(d); err != nil {
			return err
		}
	}
	return a.approvals.Approve(d)
}
func (a *localJobsActions) Revoke(id string) error { return a.approvals.Revoke(id) }
func (a *localJobsActions) SetPaused(id string, paused bool) error {
	return withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		m := map[string]bool{}
		path := filepath.Join(a.dir, "paused.json")
		if err := readJobsJSON(path, &m); err != nil {
			return err
		}
		if m == nil {
			m = map[string]bool{}
		}
		if paused {
			m[id] = true
		} else {
			delete(m, id)
		}
		return writeJobsJSON(path, m)
	})
}

func jobsRepoRoot(repo string) (string, error) {
	b, err := exec.Command("git", "-C", repo, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("locate repo %q: %w", repo, err)
	}
	return filepath.Abs(strings.TrimSpace(string(b)))
}
func jobsRepoID(repo string) (string, error) {
	b, err := exec.Command("git", "-C", repo, "config", "--get", "remote.origin.url").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "local:" + repo, nil
		}
		return "", fmt.Errorf("read origin for %s: %w", repo, err)
	}
	return jobs.RepoID(string(b))
}
func jobsYAMLPath(repo string) string { return filepath.Join(repo, ".partyline", "jobs.yaml") }

func jobsYAML(repo string) (*yaml.Node, error) {
	b, err := os.ReadFile(jobsYAMLPath(repo))
	if err != nil {
		return nil, err
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		return nil, err
	}
	if len(n.Content) != 1 || n.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("jobs.yaml must be a mapping")
	}
	// Decode generically to reject duplicate keys without allowing a typed
	// error in one entry to hide its valid siblings. Core validation is per row.
	var raw map[string]any
	if err := n.Decode(&raw); err != nil {
		return nil, err
	}
	return &n, nil
}
func jobsMapValue(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
func setJobsMapValue(n *yaml.Node, key string, v *yaml.Node) {
	n.Style = 0
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content[i+1] = v
			return
		}
	}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}
func jobsNode(v any) *yaml.Node {
	n := new(yaml.Node)
	if err := n.Encode(v); err != nil {
		panic(err)
	}
	return n
}

func jobsPrompt(repo, path string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(filepath.Join(repo, filepath.FromSlash(path)))
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(repo, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("prompt must stay inside the repo")
	}
	return os.ReadFile(resolved)
}

func jobsDefinition(repo, id string, f jobs.File, name string) (jobs.Definition, error) {
	job := f.Jobs[name]
	prompt, err := jobsPrompt(repo, job.Prompt)
	if err != nil {
		return jobs.Definition{}, err
	}
	if job.Browser != "required" {
		return jobs.NewDefinition(id, f, name, prompt)
	}
	check, err := jobsReadBrowserScript(repo, job.BrowserCheck)
	if err != nil {
		return jobs.Definition{}, fmt.Errorf("job %s: browser-check: %w", name, err)
	}
	return jobs.NewDefinition(id, f, name, prompt, check)
}

func validateJobsDocument(repo string, n *yaml.Node) (jobs.File, error) {
	f, err := readJobsDocument(repo, n)
	if err == nil && f.Coordination.Mode != jobs.ModeLocalOnly {
		return f, errors.New("edit coordinated job definitions in jobs.yaml")
	}
	return f, err
}

func readJobsDocument(repo string, n *yaml.Node) (jobs.File, error) {
	b, err := yaml.Marshal(n)
	if err != nil {
		return jobs.File{}, err
	}
	f, err := jobs.Parse(b)
	if err != nil {
		return f, err
	}
	for _, j := range f.Jobs {
		if _, err := jobsPrompt(repo, j.Prompt); err != nil {
			return f, fmt.Errorf("job %s: prompt: %w", j.Name, err)
		}
	}
	return f, nil
}

// prepareJobsSave is shared by the form preview and Save. It never writes.
func prepareJobsSave(repo string, j jobs.Job, c jobs.Coordination) (*yaml.Node, error) {
	n, err := jobsYAML(repo)
	if errors.Is(err, os.ErrNotExist) {
		n = jobsNode(jobs.File{Jobs: map[string]jobs.Job{}})
		n = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{n}}
	} else if err != nil {
		return nil, err
	}
	top := n.Content[0]
	setJobsMapValue(top, "coordination", jobsNode(c))
	entries := jobsMapValue(top, "jobs")
	if entries == nil || entries.Kind != yaml.MappingNode {
		return nil, errors.New("jobs must be a mapping")
	}
	setJobsMapValue(entries, j.Name, jobsNode(j))
	validated, err := validateJobsDocument(repo, n)
	if err != nil {
		return nil, err
	}
	j.Description = validated.Jobs[j.Name].Description
	j.Model = validated.Jobs[j.Name].Model
	setJobsMapValue(entries, j.Name, jobsNode(j))
	return n, nil
}

func (a *localJobsActions) Save(repo string, j jobs.Job, c jobs.Coordination, reviewedDiff ...string) error {
	root, err := jobsRepoRoot(repo)
	if err != nil {
		return err
	}
	return withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		n, err := prepareJobsSave(root, j, c)
		if err != nil {
			return err
		}
		if err := checkJobsReview(root, n, reviewedDiff); err != nil {
			return err
		}
		// Check identity and registry before publishing the validated file.
		if _, err := jobsRepoID(root); err != nil {
			return err
		}
		var repos []string
		registry := filepath.Join(a.dir, "repos.json")
		if err := readJobsJSON(registry, &repos); err != nil {
			return err
		}
		found := false
		for _, r := range repos {
			if r == root {
				found = true
			}
		}
		if !found {
			repos = append(repos, root)
			sort.Strings(repos)
		}
		b, err := yaml.Marshal(n)
		if err != nil {
			return err
		}
		// Register first: a failure writing YAML leaves only an empty registered repo,
		// never a successfully saved job invisible to the watcher.
		if err := writeJobsJSON(registry, repos); err != nil {
			return err
		}
		return writeJobsAtomic(jobsYAMLPath(root), b)
	})
}
func (a *localJobsActions) Delete(repo, name string, reviewedDiff ...string) error {
	root, err := jobsRepoRoot(repo)
	if err != nil {
		return err
	}
	return withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		n, err := prepareJobsDelete(root, name)
		if err != nil {
			return err
		}
		if err := checkJobsReview(root, n, reviewedDiff); err != nil {
			return err
		}
		b, err := yaml.Marshal(n)
		if err != nil {
			return err
		}
		return writeJobsAtomic(jobsYAMLPath(root), b)
	})
}
func prepareJobsDelete(repo, name string) (*yaml.Node, error) {
	n, err := jobsYAML(repo)
	if err != nil {
		return nil, err
	}
	entries := jobsMapValue(n.Content[0], "jobs")
	if entries == nil || entries.Kind != yaml.MappingNode {
		return nil, errors.New("jobs must be a mapping")
	}
	for i := 0; i+1 < len(entries.Content); i += 2 {
		if entries.Content[i].Value == name {
			entries.Content = append(entries.Content[:i], entries.Content[i+2:]...)
			return n, nil
		}
	}
	return nil, fmt.Errorf("no job %q", name)
}

// Check the reviewed proposal under the same service lock as the write. Other
// CLI/UI writers cannot change it between confirmation and publication.
func checkJobsReview(repo string, n *yaml.Node, reviewed []string) error {
	if len(reviewed) == 0 {
		return nil
	}
	before, err := os.ReadFile(jobsYAMLPath(repo))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	after, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	if jobsYAMLDiff(before, after) != reviewed[0] {
		return errors.New("jobs.yaml changed; escape and review again")
	}
	return nil
}

func jobsTrigger(j jobs.Job) string {
	if j.On.Event != "" {
		return j.On.Event
	}
	fields := strings.Fields(j.On.Schedule)
	if len(fields) == 5 && fields[2] == "*" && fields[3] == "*" && fields[4] == "*" {
		var minute, hour int
		if _, err := fmt.Sscanf(fields[0], "%d", &minute); err == nil {
			if _, err := fmt.Sscanf(fields[1], "%d", &hour); err == nil && fields[0] == fmt.Sprint(minute) && fields[1] == fmt.Sprint(hour) {
				return fmt.Sprintf("daily %02d:%02d", hour, minute)
			}
		}
	}
	return j.On.Schedule
}
func (a *localJobsActions) Rows() ([]jobRow, error) {
	var rows []jobRow
	err := withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		var repos []string
		if err := readJobsJSON(filepath.Join(a.dir, "repos.json"), &repos); err != nil {
			return err
		}
		paused := map[string]bool{}
		if err := readJobsJSON(filepath.Join(a.dir, "paused.json"), &paused); err != nil {
			return err
		}
		hashes, err := a.approvals.hashes()
		if err != nil {
			return err
		}
		sort.Strings(repos)
		now := time.Now()
		for _, repo := range repos {
			n, err := jobsYAML(repo)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				rows = append(rows, jobRow{Repo: repo, Problems: []string{err.Error()}})
				continue
			}
			entries := jobsMapValue(n.Content[0], "jobs")
			if entries == nil || entries.Kind != yaml.MappingNode {
				rows = append(rows, jobRow{Repo: repo, Problems: []string{"jobs must be a mapping"}})
				continue
			}
			id, idErr := jobsRepoID(repo)
			var repoRows []jobRow
			// Validate each entry with the core parser so a broken sibling cannot hide valid jobs.
			for i := 0; i+1 < len(entries.Content); i += 2 {
				name := entries.Content[i].Value
				top := *n.Content[0]
				top.Content = append([]*yaml.Node(nil), top.Content...)
				single := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: entries.Content[i : i+2]}
				setJobsMapValue(&top, "jobs", single)
				doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{&top}}
				row := jobRow{Repo: repo}
				f, problem := readJobsDocument(repo, doc)
				if problem == nil {
					problem = idErr
				}
				if problem != nil {
					row.Problems = []string{fmt.Sprintf("job %s: %v", name, problem)}
				} else {
					row.Def, err = jobsDefinition(repo, id, f, name)
					if err != nil {
						row.Problems = []string{err.Error()}
					} else {
						row.Trigger = jobsTrigger(row.Def.Job)
						if !paused[row.Def.ID()] {
							row.Next = nextJobsRun(row.Def.Job.On.Schedule, f.Coordination.TZ, now)
						}
						row.ApprovalHash = hashes[row.Def.ID()]
						row.Approved = row.ApprovalHash == row.Def.Hash()
					}
				}
				if idErr == nil {
					jobID := id + "#" + name
					row.Paused = paused[jobID]
					history, err := a.History(jobID)
					if err != nil {
						return err
					}
					row.History = history
					if len(history) > 0 {
						row.Last = &history[0]
					}
					for k := range history {
						if history[k].HoldsLock() {
							row.Active = &history[k]
							row.Activity = jobsReadActivity(a.store.Dir(jobID, history[k].ID))
							row.Deadline = jobsLaunchDeadline(a.store.Dir(jobID, history[k].ID))
							break
						}
					}
				}
				repoRows = append(repoRows, row)
			}
			// YAML order is retained, making rows stable across reloads.
			rows = append(rows, repoRows...)
		}
		return nil
	})
	return rows, err
}

// RunsPage retains only one page and recovers supervisor state for visible runs.
func (a *localJobsActions) RunsPage(before *jobs.Run, limit int) ([]jobs.Run, bool, error) {
	page, more, err := a.store.Page(before, limit)
	if err != nil {
		return nil, false, err
	}
	if runner, ok := a.runner.(*localJobsRunner); ok {
		for i := range page {
			if page[i].State != jobs.Missed {
				page[i], err = runner.refreshForJob(page[i].JobID, page[i].ID, false)
				if err != nil {
					return nil, false, err
				}
			}
		}
	}
	return page, more, nil
}
