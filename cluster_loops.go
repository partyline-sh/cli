package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

// The wire carries only Spec. Executable text and the absolute checkout path
// come exclusively from the worker's own content-addressed approval.
type clusterLoopManifest struct {
	Project string     `json:"project"`
	Branch  string     `json:"branch"`
	Base    string     `json:"base"`
	Briefs  []string   `json:"briefs"`
	Checks  []string   `json:"checks"`
	Config  loopConfig `json:"config"`
}
type clusterLoopApproval struct {
	Repo     string
	Manifest clusterLoopManifest
}

var clusterLoopDigest = regexp.MustCompile("^[a-f0-9]{64}$")

func (m clusterLoopManifest) spec() cluster.Spec {
	b, _ := json.Marshal(m)
	return cluster.Spec{Job: "loop:" + m.Project + "#" + m.Branch, Definition: cluster.Fingerprint(string(b)), Head: m.Base}
}

func readLoopManifest(path string) (clusterLoopManifest, error) {
	var m clusterLoopManifest
	file, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return m, err
	}
	if len(b) > 1<<20 {
		return m, errors.New("manifest exceeds 1 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&m); err != nil {
		return m, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return m, errors.New("expected one manifest")
	}
	return m, m.validate()
}

func (m clusterLoopManifest) validate() error {
	if !clusterProject.MatchString(m.Project) || !clusterCommit.MatchString(m.Base) {
		return errors.New("manifest requires canonical project and full base commit")
	}
	if len(m.Branch) > 220 || strings.HasPrefix(m.Branch, "-") || termSafe(m.Branch) != m.Branch || m.Branch == "HEAD" || exec.Command("git", "check-ref-format", "refs/heads/"+m.Branch).Run() != nil {
		return errors.New("invalid target branch")
	}
	if len(m.Briefs) < 1 || len(m.Briefs) > 64 || len(m.Checks) < 1 || len(m.Checks) > 64 {
		return errors.New("manifest requires 1 to 64 briefs and checks")
	}
	for _, b := range m.Briefs {
		if err := checkBrief(b); err != nil {
			return err
		}
	}
	for _, c := range m.Checks {
		if strings.TrimSpace(c) == "" {
			return errors.New("empty check")
		}
	}
	if err := checkCheckCommands(m.Checks); err != nil {
		return err
	}
	if err := m.Config.validate(); err != nil {
		return err
	}
	builders := configBuilders(&m.Config)
	if len(builders) == 0 {
		return errors.New("manifest requires an explicit builder")
	}
	return m.Config.validateQuickBuilders(builders)
}

func clusterServicePath(path string) error {
	root := os.Getenv("PARTYLINE_SERVICE_ROOT")
	if root == "" {
		return nil
	}
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return errors.New("worker service paths must be absolute")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	// For a proposed checkout, check its nearest existing parent. Lstat
	// distinguishes a dangling symlink from a path yet to be created.
	current := filepath.Clean(path)
	for {
		_, err = os.Lstat(current)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || current == filepath.Dir(current) {
			return err
		}
		current = filepath.Dir(current)
	}
	current, err = filepath.EvalSymlinks(current)
	if err != nil {
		return err
	}
	if !insideCheckPath(current, root) {
		return errors.New("worker repository and checkout must be inside PARTYLINE_SERVICE_ROOT")
	}
	var rootStat, pathStat syscall.Stat_t
	if err = syscall.Stat(root, &rootStat); err != nil {
		return err
	}
	if err = syscall.Stat(current, &pathStat); err != nil {
		return err
	}
	if rootStat.Dev != pathStat.Dev {
		return errors.New("worker repository and checkout must use the PARTYLINE_SERVICE_ROOT filesystem")
	}
	return nil
}
func (a clusterLoopApproval) checkRepo() error {
	if err := clusterServicePath(a.Repo); err != nil {
		return err
	}
	gitDir, err := gitLoop(a.Repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if err = clusterServicePath(gitDir); err != nil {
		return err
	}
	id, err := jobsRepoID(a.Repo)
	if err != nil || id != a.Manifest.Project {
		return errors.New("worker origin differs from approved project")
	}
	head, err := gitLoop(a.Repo, "rev-parse", "HEAD")
	if err != nil || head != a.Manifest.Base {
		return errors.New("worker HEAD differs from approved base")
	}
	if _, err := gitLoop(a.Repo, "show-ref", "--verify", "--quiet", "refs/heads/"+a.Manifest.Branch); err == nil {
		return errors.New("target branch already exists")
	}
	return boundaryAllowsLaunch(&Spec{Run: "loop", Label: "a coordinated loop", Dir: a.Repo})
}

func (n clusterNode) approvalDir() string { return filepath.Join(n.dir, "loop-approvals") }
func (n clusterNode) approval(hash string) (clusterLoopApproval, error) {
	var a clusterLoopApproval
	if !clusterLoopDigest.MatchString(hash) {
		return a, errors.New("invalid manifest digest")
	}
	if err := readJobsJSON(filepath.Join(n.approvalDir(), hash+".json"), &a); err != nil {
		return a, err
	}
	if a.Repo == "" || a.Manifest.spec().Definition != hash {
		return a, errors.New("worker has no matching manifest approval")
	}
	return a, nil
}
func (n clusterNode) loopOffers() ([]cluster.Spec, error) {
	entries, err := os.ReadDir(n.approvalDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []cluster.Spec
	for _, e := range entries {
		hash, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		a, err := n.approval(hash)
		if err != nil {
			return nil, err
		}
		if a.checkRepo() == nil {
			out = append(out, a.Manifest.spec())
		}
	}
	return out, nil
}

func (n clusterNode) loopCLI(args []string, out io.Writer) error {
	if len(args) == 3 && (args[0] == "approve" || args[0] == "queue") {
		m, err := readLoopManifest(args[2])
		if err != nil {
			return err
		}
		spec := m.spec()
		if args[0] == "queue" {
			db, err := n.database()
			if err != nil {
				return err
			}
			defer db.Close()
			id, err := db.ReserveLoop(args[1], spec, time.Now())
			if err == nil {
				fmt.Fprintln(out, id)
			}
			return err
		}
		if _, err = n.worker(); err != nil {
			return err
		}
		root, err := gitLoop(args[1], "rev-parse", "--show-toplevel")
		if err != nil {
			return err
		}
		a := clusterLoopApproval{Repo: resolvedDir(root), Manifest: m}
		if err = a.checkRepo(); err != nil {
			return err
		}
		err = withJobsFileLock(filepath.Join(n.dir, "loop-approvals.lock"), func() error {
			path := filepath.Join(n.approvalDir(), spec.Definition+".json")
			var old clusterLoopApproval
			if err := readJobsJSON(path, &old); err != nil {
				return err
			}
			if old.Repo != "" && old.Repo != a.Repo {
				return errors.New("revoke this manifest before changing its checkout")
			}
			return writeJobsJSON(path, a)
		})
		if err == nil {
			fmt.Fprintln(out, spec.Definition)
		}
		return err
	}
	if len(args) == 2 && clusterLoopDigest.MatchString(args[1]) {
		switch args[0] {
		case "cancel":
			db, err := n.database()
			if err != nil {
				return err
			}
			defer db.Close()
			return db.CancelLoop(args[1])
		case "revoke":
			return withJobsFileLock(filepath.Join(n.dir, "loop-approvals.lock"), func() error { return os.Remove(filepath.Join(n.approvalDir(), args[1]+".json")) })
		case "_start":
			return n.bootstrapClusterLoop(args[1])
		}
	}
	if len(args) == 3 && args[0] == "reconcile" && clusterLoopDigest.MatchString(args[1]) && args[2] == "--writers-stopped" {
		return n.reconcile(args[1], "loop-stopped")
	}
	return errors.New("see ptln cluster --help for loop arguments")
}
