package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func jobsStateFixture(t *testing.T, script string) jobsRunnerFixture {
	t.Helper()
	f := newJobsRunnerFixture(t, script)
	t.Setenv("HOME", f.home)
	f.d.Job.State = true
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	return f
}
func jobsStateRun(t *testing.T, f jobsRunnerFixture) jobs.Run {
	t.Helper()
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	return jobsRunnerWait(t, f.r, run.ID)
}
func jobsStateRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	jobsTestOK(t, err)
	return string(b)
}
func TestJobsStateParse(t *testing.T) {
	f := jobs.File{Coordination: jobsTestCoord(), Jobs: map[string]jobs.Job{"news": jobsTestJob("news")}}
	d, err := jobs.NewDefinition("repo", f, "news", []byte("prompt"))
	jobsTestOK(t, err)
	before := d.Hash()
	// Reconstruct the pre-change canonical encoding by removing only the new key.
	b, err := json.Marshal(d)
	jobsTestOK(t, err)
	if bytes.Contains(b, []byte(`"state"`)) {
		t.Fatal("false state changed legacy encoding")
	}
	type legacyJob struct {
		Name         string            `json:"name"`
		Engine       string            `json:"engine"`
		Prompt       string            `json:"prompt"`
		Capabilities []jobs.Capability `json:"capabilities,omitempty"`
		Limit        jobs.Limit        `json:"limit"`
		On           jobs.Trigger      `json:"on"`
		Notify       []string          `json:"notify,omitempty"`
		Catchup      string            `json:"catchup,omitempty"`
	}
	var old legacyJob
	jb, _ := json.Marshal(d.Job)
	jobsTestOK(t, json.Unmarshal(jb, &old))
	legacy := struct {
		Repo         string            `json:"repo"`
		Coordination jobs.Coordination `json:"coordination"`
		Job          legacyJob         `json:"job"`
		Prompt       string            `json:"prompt_sha256"`
	}{d.RepoID, d.Coordination, old, d.PromptSHA256}
	lb, _ := json.Marshal(legacy)
	if !bytes.Equal(b, lb) {
		t.Fatalf("legacy serialization changed: %s vs %s", b, lb)
	}
	parsed, err := jobs.Parse([]byte("coordination:\n  mode: local-only\n  tz: UTC\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n    state: true\n"))
	jobsTestOK(t, err)
	if !parsed.Jobs["news"].State {
		t.Fatal("state not parsed")
	}
	d.Job.State = true
	if d.Hash() == before {
		t.Fatal("state not in definition hash")
	}
}

const jobsStateWrite = `mkdir -p "$PTLN_JOB_STATE_OUT"
printf one > "$PTLN_JOB_STATE_OUT/findings.jsonl"
` + jobsRunnerSuccess

func TestJobsStateRoundTrip(t *testing.T) {
	script := `test -d "$PTLN_JOB_STATE_IN/agent" && test -d "$PTLN_JOB_STATE_IN/human" || exit 3
mkdir -p "$PTLN_JOB_STATE_OUT"
if test -f "$PTLN_JOB_STATE_IN/agent/findings.jsonl"; then
 test "$(cat "$PTLN_JOB_STATE_IN/agent/findings.jsonl")" = one || exit 4
 printf two > "$PTLN_JOB_STATE_OUT/findings.jsonl"
else
 printf one > "$PTLN_JOB_STATE_OUT/findings.jsonl"
fi
` + jobsRunnerSuccess
	f := jobsStateFixture(t, script)
	for i := 0; i < 2; i++ {
		run := jobsStateRun(t, f)
		if run.State != jobs.Succeeded || run.StateNote != "updated" {
			t.Fatalf("%+v", run)
		}
	}
	dir := f.r.stateDir(f.d.ID())
	if jobsStateRead(t, filepath.Join(dir, "current/agent/findings.jsonl")) != "two" || jobsStateRead(t, filepath.Join(dir, "previous-agent/findings.jsonl")) != "one" {
		t.Fatal("replacement failed")
	}
	info, err := os.Stat(dir)
	jobsTestOK(t, err)
	if info.Mode().Perm() != 0700 {
		t.Fatal(info.Mode())
	}
}
func TestJobsStateFailedRunKeeps(t *testing.T) {
	f := jobsStateFixture(t, jobsStateWrite+"exit 1\n")
	jobsTestOK(t, f.r.withState(f.d.ID(), &bytes.Buffer{}, func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "current/agent/old"), []byte("old"), 0600)
	}))
	run := jobsStateRun(t, f)
	if run.State != jobs.Failed || run.StateNote != "unchanged" {
		t.Fatalf("%+v", run)
	}
	if jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/agent/old")) != "old" {
		t.Fatal("changed")
	}
	_, err := os.Lstat(filepath.Join(f.r.base(), "worktrees", run.ID, ".job-state"))
	if !os.IsNotExist(err) {
		t.Fatalf("state copy retained: %v", err)
	}
}
func TestJobsStateRejects(t *testing.T) {
	cases := map[string]string{
		"symlink": `ln -s /etc/passwd "$PTLN_JOB_STATE_OUT/link"`,
		"count":   `i=0; while test "$i" -lt 51; do touch "$PTLN_JOB_STATE_OUT/$i"; i=$((i+1)); done`,
		// /dev/urandom is readable in the check sandbox; /dev/zero is not.
		"bytes": `dd if=/dev/urandom of="$PTLN_JOB_STATE_OUT/large" bs=1048576 count=3 || exit 1`,
		"name":  `touch "$PTLN_JOB_STATE_OUT/a..b"`,
		"depth": `mkdir -p "$PTLN_JOB_STATE_OUT/a/b"; touch "$PTLN_JOB_STATE_OUT/a/b/c"`,
		"human": `mkdir "$PTLN_JOB_STATE_OUT/human"; touch "$PTLN_JOB_STATE_OUT/human/feedback.jsonl"`,
		"fifo":  `mkfifo "$PTLN_JOB_STATE_OUT/pipe"`,
	}
	for name, script := range cases {
		t.Run(name, func(t *testing.T) {
			f := jobsStateFixture(t, "mkdir -p \"$PTLN_JOB_STATE_OUT\"\n"+script+"\n"+jobsRunnerSuccess)
			jobsTestOK(t, f.r.withState(f.d.ID(), &bytes.Buffer{}, func(dir string) error {
				return os.WriteFile(filepath.Join(dir, "current/agent/old"), []byte("old"), 0600)
			}))
			run := jobsStateRun(t, f)
			if run.State != jobs.Succeeded || !strings.HasPrefix(run.StateNote, "rejected: ") {
				t.Fatalf("%+v", run)
			}
			if name == "bytes" && run.StateNote != "rejected: state exceeds 2 MiB" {
				t.Fatalf("unexpected size rejection: %s", run.StateNote)
			}
			if jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/agent/old")) != "old" {
				t.Fatal("changed")
			}
		})
	}
}
func TestJobsStateEnv(t *testing.T) {
	f := jobsStateFixture(t, `test -d "$PTLN_JOB_STATE_IN/agent" && test "$PTLN_JOB_STATE_IN" -ef "$PWD/.job-state" || exit 3
test "$PTLN_JOB_STATE_OUT" = "$PTLN_JOB_RESULT_DIR/state" || exit 4
`+jobsRunnerSuccess)
	if run := jobsStateRun(t, f); run.State != jobs.Succeeded {
		t.Fatalf("%+v", run)
	}
}
func TestJobsStateOptIn(t *testing.T) {
	f := newJobsRunnerFixture(t, `test ! -e .job-state || exit 3
test -z "${PTLN_JOB_STATE_IN+x}" && test -z "${PTLN_JOB_STATE_OUT+x}" || exit 4
`+jobsRunnerSuccess)
	t.Setenv("HOME", f.home)
	t.Setenv("PTLN_JOB_STATE_IN", "inherited")
	t.Setenv("PTLN_JOB_STATE_OUT", "inherited")
	if run := jobsStateRun(t, f); run.State != jobs.Succeeded {
		t.Fatalf("%+v", run)
	}
	if _, err := os.Stat(filepath.Join(f.r.base(), "state")); !os.IsNotExist(err) {
		t.Fatalf("state created: %v", err)
	}
}
func jobsStateCLI(t *testing.T, f jobsRunnerFixture) (*jobsCLI, *bytes.Buffer) {
	t.Helper()
	// Use the real registry, with an enabled definition in jobs.yaml.
	jobsTestOK(t, os.MkdirAll(filepath.Join(f.repo, ".partyline"), 0700))
	jobsTestOK(t, os.WriteFile(filepath.Join(f.repo, ".partyline/jobs.yaml"), []byte("coordination:\n  mode: local-only\n  tz: UTC\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n    state: true\n"), 0600))
	actions := newJobsActions(f.home, f.r.store, f.r)
	_, err := actions.RegisterRepo(f.repo)
	jobsTestOK(t, err)
	out := &bytes.Buffer{}
	return &jobsCLI{actions: actions, repo: f.repo, out: out}, out
}
func TestJobsStateCLI(t *testing.T) {
	f := jobsStateFixture(t, jobsRunnerSuccess)
	c, out := jobsStateCLI(t, f)
	source := filepath.Join(f.home, "feedback")
	jobsTestWrite(t, source, "feedback\n")
	jobsTestOK(t, c.run([]string{"state", "news", "--add", "feedback.jsonl", source}))
	jobsTestOK(t, c.run([]string{"state", "news"}))
	if !strings.Contains(out.String(), "human/feedback.jsonl\t9 bytes\t") {
		t.Fatal(out.String())
	}
	out.Reset()
	jobsTestOK(t, c.run([]string{"state", "news", "--path"}))
	if strings.TrimSpace(out.String()) != filepath.Join(f.r.stateDir(f.d.ID()), "current") {
		t.Fatal(out.String())
	}
}
func TestJobsStateHumanOwned(t *testing.T) {
	f := jobsStateFixture(t, `touch "$PTLN_JOB_RESULT_DIR/ready"
while test ! -f "$PTLN_JOB_RESULT_DIR/go"; do sleep 0.01; done
`+jobsStateWrite)
	c, _ := jobsStateCLI(t, f)
	source := filepath.Join(f.home, "feedback")
	jobsTestWrite(t, source, "first\n")
	jobsTestOK(t, c.run([]string{"state", "news", "--add", "feedback.jsonl", source}))
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	until := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(run.ResultDir, "ready")); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("engine not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	jobsTestWrite(t, source, "second\n")
	jobsTestOK(t, c.run([]string{"state", "news", "--append", "--add", "feedback.jsonl", source}))
	jobsTestWrite(t, filepath.Join(run.ResultDir, "go"), "")
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded {
		t.Fatalf("%+v", run)
	}
	if got := jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/human/feedback.jsonl")); got != "first\nsecond\n" {
		t.Fatal(got)
	}
}
func TestJobsStateCrashRecovery(t *testing.T) {
	for _, generation := range []string{"previous-agent", "next-agent"} {
		t.Run(generation, func(t *testing.T) {
			f := jobsStateFixture(t, `test "$(cat "$PTLN_JOB_STATE_IN/agent/old")" = saved || exit 4
`+jobsRunnerSuccess)
			dir := f.r.stateDir(f.d.ID())
			jobsTestOK(t, os.MkdirAll(filepath.Join(dir, generation), 0700))
			jobsTestWrite(t, filepath.Join(dir, generation, "old"), "saved")
			run := jobsStateRun(t, f)
			if run.State != jobs.Succeeded {
				t.Fatalf("%+v", run)
			}
			if !strings.Contains(jobsStateRead(t, run.LogPath), "state: recovered agent from "+generation) {
				t.Fatal("missing recovery log")
			}
		})
	}
}
func TestJobsStateReadOnlyInRun(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS sandbox-exec")
	}
	p := jobsIsolationPaths(t)
	state := filepath.Join(p[1], ".job-state")
	jobsTestOK(t, os.MkdirAll(filepath.Join(state, "agent"), 0700))
	jobsTestWrite(t, filepath.Join(state, "agent/old"), "saved")
	profile, err := jobsSandboxProfile(p[0], p[1], p[2], p[3], p[4], p[5], p[6], p[7], jobsSandboxOptions{State: true})
	jobsTestOK(t, err)
	// A fake engine inside the real sandbox reads input and tries both file and directory writes.
	script := fmt.Sprintf(`test "$(cat %q)" = saved || exit 3
if printf change > %q; then exit 4; fi
if mkdir %q; then exit 5; fi
printf allowed > %q
`, filepath.Join(state, "agent/old"), filepath.Join(state, "agent/old"), filepath.Join(state, "human"), filepath.Join(p[1], "engine-output"))
	cmd := exec.Command("/usr/bin/sandbox-exec", "-p", profile, "/bin/sh", "-c", script)
	out, err := cmd.CombinedOutput()
	if err != nil && strings.Contains(string(out), "sandbox_apply: Operation not permitted") {
		t.Skip("host disallows sandbox-exec (already inside an outer sandbox); run the acceptance gate outside the builder")
	}
	if err != nil {
		t.Fatalf("real sandbox fake engine: %v\n%s", err, out)
	}
	if jobsStateRead(t, filepath.Join(state, "agent/old")) != "saved" {
		t.Fatal("input changed")
	}
}

func TestJobsStateInvalidResultKeeps(t *testing.T) {
	f := jobsStateFixture(t, `mkdir -p "$PTLN_JOB_STATE_OUT"
printf new > "$PTLN_JOB_STATE_OUT/new"
printf '{"token":"wrong","status":"succeeded"}' > "$PTLN_JOB_RESULT_DIR/result.json"
`)
	jobsTestOK(t, f.r.withState(f.d.ID(), &bytes.Buffer{}, func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "current/agent/old"), []byte("old"), 0600)
	}))
	run := jobsStateRun(t, f)
	if run.State != jobs.Failed || run.StateNote != "unchanged" {
		t.Fatalf("%+v", run)
	}
	if jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/agent/old")) != "old" {
		t.Fatal("changed")
	}
}
func TestJobsStateFullDisposableInput(t *testing.T) {
	f := jobsStateFixture(t, `printf modified > "$PTLN_JOB_STATE_IN/agent/old"
rm -rf "$PTLN_JOB_STATE_IN/human"
`+jobsRunnerSuccess)
	f.d.Job.Capabilities = []jobs.Capability{jobs.CapFull}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	jobsTestOK(t, f.r.withState(f.d.ID(), &bytes.Buffer{}, func(dir string) error {
		if err := os.WriteFile(filepath.Join(dir, "current/agent/old"), []byte("old"), 0600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "current/human/feedback"), []byte("feedback"), 0600)
	}))
	run := jobsStateRun(t, f)
	if run.State != jobs.Succeeded || run.StateNote != "unchanged" {
		t.Fatalf("%+v", run)
	}
	if jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/agent/old")) != "old" || jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/human/feedback")) != "feedback" {
		t.Fatal("throwaway copy affected persisted state")
	}
}
func TestJobsStateRecoveryFallback(t *testing.T) {
	f := jobsStateFixture(t, jobsRunnerSuccess)
	dir := f.r.stateDir(f.d.ID())
	jobsTestOK(t, os.MkdirAll(filepath.Join(dir, "next-agent"), 0700))
	jobsTestOK(t, os.Symlink("/etc/passwd", filepath.Join(dir, "next-agent/link")))
	jobsTestOK(t, os.MkdirAll(filepath.Join(dir, "previous-agent"), 0700))
	jobsTestWrite(t, filepath.Join(dir, "previous-agent/old"), "old")
	c, out := jobsStateCLI(t, f)
	jobsTestOK(t, c.run([]string{"state", "news", "--path"}))
	if strings.TrimSpace(out.String()) != filepath.Join(dir, "current") {
		t.Fatalf("recovery polluted --path: %q", out.String())
	}
	if jobsStateRead(t, filepath.Join(dir, "current/agent/old")) != "old" {
		t.Fatal("fallback failed")
	}
}
func TestJobsStateHumanValidation(t *testing.T) {
	f := jobsStateFixture(t, jobsRunnerSuccess)
	c, _ := jobsStateCLI(t, f)
	source := filepath.Join(f.home, "source")
	jobsTestWrite(t, source, strings.Repeat("x", jobsStateBytes))
	jobsTestOK(t, c.run([]string{"state", "news", "--add", "feedback", source}))
	jobsTestWrite(t, source, "x")
	if err := c.run([]string{"state", "news", "--append", "--add", "feedback", source}); err == nil {
		t.Fatal("oversized append accepted")
	}
	if len(jobsStateRead(t, filepath.Join(f.r.stateDir(f.d.ID()), "current/human/feedback"))) != jobsStateBytes {
		t.Fatal("rejected append changed human state")
	}
	if err := c.run([]string{"state", "news", "--add", "../escape", source}); err == nil {
		t.Fatal("escape accepted")
	}
}

func TestJobsStateAddAndForm(t *testing.T) {
	jobsTestSandboxAvailable(t)
	f := jobsStateFixture(t, jobsRunnerSuccess)
	c, _ := jobsStateCLI(t, f)
	c.in = strings.NewReader("add\nprompt.md\nhourly\ncodex\nwrite-worktree, network\nlocal-only\nUTC\n\ntrue\n")
	jobsTestOK(t, c.run([]string{"add"}))
	parsed, err := jobs.Parse([]byte(jobsStateRead(t, jobsYAMLPath(f.repo))))
	jobsTestOK(t, err)
	if !parsed.Jobs["add"].State {
		t.Fatal("add did not save state")
	}
	// A job named add remains an ordinary selection for the state command.
	jobsTestOK(t, c.run([]string{"state", "add", "--path"}))
	form := jobsTabForm{values: [12]string{f.repo, "form-job", "prompt.md", "hourly", "codex", "write-worktree, network", "local-only", "UTC", "", "true"}}
	j, coord, err := form.definition()
	jobsTestOK(t, err)
	if !j.State {
		t.Fatal("form did not enable state")
	}
	jobsTestOK(t, c.actions.Save(f.repo, j, coord))
	parsed, err = jobs.Parse([]byte(jobsStateRead(t, jobsYAMLPath(f.repo))))
	jobsTestOK(t, err)
	if !parsed.Jobs["form-job"].State {
		t.Fatal("form state lost on save")
	}
	form.values[9] = "invalid"
	if _, _, err := form.definition(); err == nil {
		t.Fatal("invalid state setting accepted")
	}
}
