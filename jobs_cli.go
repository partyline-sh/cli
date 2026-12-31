package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"partyline.sh/partyline/internal/clispec"
	"partyline.sh/partyline/internal/jobs"
)

// jobsText renders untrusted values without terminal controls or invisible format characters.
func jobsText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type jobsCLI struct {
	actions jobsActions
	repo    string
	in      io.Reader
	out     io.Writer
	getenv  func(string) string
}

// jobsTabEntry opens the Jobs UI; a variable so tests can check what happens before it.
var jobsTabEntry = jobsTabMain

func jobsMain(args []string) {
	home, err := os.UserHomeDir()
	if err == nil {
		var repo string
		repo, err = os.Getwd()
		if err == nil {
			actions := newJobsActions(home, jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}, nil)
			// Every jobs command, the UI included, picks up a jobs.yaml that arrived through git.
			jobsRegisterHere(actions, repo, os.Stderr)
			// The UI entrypoint owns its own terminal lifecycle.
			if len(args) == 1 && args[0] == "tab" {
				jobsTabEntry()
				return
			}
			c := jobsCLI{actions: actions, repo: repo, in: os.Stdin, out: os.Stdout, getenv: os.Getenv}
			err = c.run(args)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, jobsText(err.Error()))
		os.Exit(1)
	}
}

func jobsTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format(time.RFC3339)
}

func (c *jobsCLI) run(args []string) error {
	if len(args) == 0 {
		return c.list()
	}
	cmd := args[0]
	if cmd == "--help" || cmd == "-h" || cmd == "help" {
		s, _ := clispec.Lookup("jobs")
		clispec.PrintHelp(c.out, s)
		return nil
	}
	if cmd == "state" {
		return c.state(args[1:])
	}
	if cmd == "notify" {
		return c.notify(args[1:])
	}
	if cmd == "done" {
		return c.done(args[1:])
	}
	if cmd == "add" {
		if len(args) != 1 {
			return errors.New("usage: ptln jobs add")
		}
		return c.add()
	}
	if cmd == "tab" {
		return errors.New("usage: ptln jobs tab (terminal entrypoint)")
	}
	switch cmd {
	case "approve", "run", "pause", "resume", "rm", "log", "stop", "accept", "show":
	default:
		return fmt.Errorf("unknown jobs command %q; see ptln jobs --help", cmd)
	}
	if len(args) != 2 {
		return fmt.Errorf("usage: ptln jobs %s <job-or-run>", cmd)
	}
	if cmd == "show" {
		// Run IDs take precedence, retaining the existing run output verbatim.
		r, err := c.actions.Runner().Get(args[1])
		if err == nil {
			c.show(r)
			return nil
		}
		if !errors.Is(err, jobs.ErrNoRun) {
			return err
		}
		row, findErr := c.find(args[1])
		if findErr != nil {
			return findErr
		}
		c.showJob(row)
		return nil
	}
	if cmd == "stop" || cmd == "accept" {
		var r jobs.Run
		var err error
		switch cmd {
		case "stop":
			r, err = c.actions.Runner().Stop(context.Background(), args[1])
		case "accept":
			r, err = c.actions.Runner().Accept(args[1])
		}
		if err != nil {
			return err
		}
		c.show(r)
		return nil
	}
	row, err := c.find(args[1])
	if err != nil {
		return err
	}
	switch cmd {
	case "approve":
		fmt.Fprintf(c.out, "Job: %s\nDefinition hash: %s\nCapabilities: read-repo (implicit), %s\n", jobsText(row.Def.ID()), row.Def.Hash(), jobsText(fmt.Sprint(row.Def.Job.Capabilities)))
		if len(row.Def.Job.Notify) > 0 {
			fmt.Fprintf(c.out, "Notify: %s\n", jobsText(strings.Join(row.Def.Job.Notify, ", ")))
		}
		if row.Def.Has(jobs.CapFull) {
			if err := c.confirm("approve full " + row.Def.Hash()); err != nil {
				return err
			}
		}
		if err := c.actions.Approve(row.Def); err != nil {
			return err
		}
		fmt.Fprintln(c.out, "Approved here.")
	case "run":
		r, err := c.actions.Runner().Start(context.Background(), row.Def, jobs.StartOptions{Slot: "manual"})
		if err != nil {
			return err
		}
		c.show(r)
	case "pause", "resume":
		if err := c.actions.SetPaused(row.Def.ID(), cmd == "pause"); err != nil {
			return err
		}
		fmt.Fprintf(c.out, "%s: %s here\n", jobsText(row.Def.ID()), cmd)
	case "log":
		runs, err := c.actions.History(row.Def.ID())
		if err != nil {
			return err
		}
		fmt.Fprintln(c.out, "RUN\tSTATE\tSTARTED\tSUMMARY")
		for _, r := range runs {
			summary := ""
			if r.Result != nil {
				summary = r.Result.Summary
			}
			fmt.Fprintf(c.out, "%s\t%s\t%s\t%s\n", jobsText(r.ID), jobsText(r.Label()+" · notify "+r.DeliveryLabel()), jobsTime(r.Started), jobsText(summary))
		}
	case "rm":
		if err := c.confirm("remove " + row.Def.ID()); err != nil {
			return err
		}
		return c.edit(row.Repo, func() error { return c.actions.Delete(row.Repo, row.Def.Job.Name) })
	}
	return nil
}

func (c *jobsCLI) find(name string) (jobRow, error) {
	rows, err := c.actions.Rows()
	if err != nil {
		return jobRow{}, err
	}
	var matches []jobRow
	for _, r := range rows {
		if r.Def.Job.Name == name || r.Def.ID() == name {
			matches = append(matches, r)
		}
	}
	if len(matches) == 0 {
		return jobRow{}, fmt.Errorf("no valid job %q (run ptln jobs to inspect definition errors)", name)
	}
	if len(matches) > 1 {
		return jobRow{}, fmt.Errorf("ambiguous job %q; use its repo#name ID", name)
	}
	return matches[0], nil
}
func (c *jobsCLI) list() error {
	rows, err := c.actions.Rows()
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "JOB\tTRIGGER\tNEXT RUN\tAPPROVED HERE\tPAUSED HERE\tLAST RESULT")
	for _, r := range rows {
		if len(r.Problems) > 0 {
			fmt.Fprintf(c.out, "%s: %s\n", jobsText(r.Repo), jobsText(strings.Join(r.Problems, "; ")))
			continue
		}
		last := "-"
		if r.Last != nil {
			last = r.Last.Label() + " · notify " + r.Last.DeliveryLabel()
			if r.Last.Result != nil {
				last += " — " + r.Last.Result.Summary
			}
		}
		fmt.Fprintf(c.out, "%s\t%s\t%s\t%t\t%t\t%s\n", jobsText(r.Def.ID()), jobsText(r.Trigger), jobsTime(r.Next), r.Approved, r.Paused, jobsText(last))
	}
	return nil
}
func (c *jobsCLI) showJob(row jobRow) {
	j := row.Def.Job
	model := j.Model
	if model == "" {
		model = "default"
	}
	fmt.Fprintf(c.out, "Job: %s\nDescription: %s\nEngine: %s\nModel: %s\n", jobsText(row.Def.ID()), jobsText(j.Description), jobsText(j.Engine), jobsText(model))
	fmt.Fprintf(c.out, "Schedule: %s (%s)\n", jobsText(j.On.Schedule), jobsText(row.Def.Coordination.TZ))
	if j.On.Event != "" {
		fmt.Fprintf(c.out, "Event: %s\n", jobsText(j.On.Event))
	}
	fmt.Fprintln(c.out, "Next 3 runs:")
	after := time.Now()
	for i := 0; i < 3; i++ {
		next := nextJobsRun(j.On.Schedule, row.Def.Coordination.TZ, after)
		fmt.Fprintf(c.out, "  %s\n", jobsTime(next))
		if next.IsZero() {
			break
		}
		after = next
	}
	fmt.Fprintf(c.out, "Approved here: %t\n", row.Approved)
	if row.Last == nil {
		fmt.Fprintln(c.out, "Last run: -")
	} else {
		fmt.Fprintf(c.out, "Last run: %s (%s), started %s\n", jobsText(row.Last.ID), jobsText(row.Last.Label()), jobsTime(row.Last.Started))
	}
}

func (c *jobsCLI) show(r jobs.Run) {
	fmt.Fprintf(c.out, "Run: %s\nJob: %s\nState: %s\nStarted: %s\nEnded: %s\nReason: %s\nOutput log: %s\nAccepted: %t\n", jobsText(r.ID), jobsText(r.JobID), jobsText(r.Label()), jobsTime(r.Started), jobsTime(r.Ended), jobsText(r.Reason), jobsText(r.LogPath), r.Accepted)
	for _, phase := range r.Phases {
		fmt.Fprintf(c.out, "Phase: %s  %s → %s  %s\n", jobsText(phase.Name), jobsTime(phase.StartedAt), jobsTime(phase.EndedAt), jobsText(phase.Note))
	}
	var activity jobs.ActivitySummary
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(r.LogPath), "activity-summary.json")); r.LogPath != "" && err == nil && json.Unmarshal(data, &activity) == nil {
		fmt.Fprintf(c.out, "Activity: %d searches, %d web opens, %d commands, %d messages\n", activity.Searches, activity.PagesOpened, activity.Commands, activity.Messages)
		if activity.Tokens != nil {
			fmt.Fprintf(c.out, "Tokens: %d input, %d output\n", activity.Tokens.AllInput(), activity.Tokens.Output)
		} else {
			fmt.Fprintln(c.out, "Tokens:")
		}
		if !activity.LastActivity.IsZero() {
			age := time.Since(activity.LastActivity)
			if age < 0 {
				age = 0
			}
			fmt.Fprintf(c.out, "Last activity: %s ago\n", age.Round(time.Second))
		}
	}
	fmt.Fprintf(c.out, "Delivery: %s\n", jobsText(r.DeliveryLabel()))
	if r.StateNote != "" {
		fmt.Fprintln(c.out, "state: "+jobsText(r.StateNote))
	}
	if r.Notify != nil {
		fmt.Fprintf(c.out, "Delivery reason: %s\n", jobsText(r.Notify.Reason))
		for i, p := range r.Notify.Parts {
			fmt.Fprintf(c.out, "  Part %d: %s HTTP %d %s\n", i+1, jobsText(p.Status), p.Code, jobsText(p.Reason))
		}
	}
	if r.Result != nil {
		fmt.Fprintf(c.out, "Summary: %s\n", jobsText(r.Result.Summary))
		for _, a := range r.Result.Artifacts {
			fmt.Fprintf(c.out, "Artifact: %s\n", jobsText(a))
		}
	}
	fmt.Fprintln(c.out, "Known remaining processes (observations may be incomplete):")
	for _, p := range r.Leftover {
		fmt.Fprintf(c.out, "  %d %s %s\n", p.PID, jobsText(p.StartTime), jobsText(p.Command))
	}
}
func (c *jobsCLI) confirm(want string) error {
	fmt.Fprintf(c.out, "Type %s to confirm: ", jobsText(want))
	line, err := bufio.NewReader(c.in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") != want {
		return errors.New("confirmation declined; nothing changed")
	}
	return nil
}
func (c *jobsCLI) edit(repo string, edit func() error) error {
	path := jobsYAMLPath(repo)
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := edit(); err != nil {
		return err
	}
	after, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// A full-file unified hunk keeps the diff useful without shelling out or interpreting file contents.
	lines := func(b []byte) []string {
		if len(b) == 0 {
			return nil
		}
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
	old, newLines := lines(before), lines(after)
	fmt.Fprintf(c.out, "--- a/.partyline/jobs.yaml\n+++ b/.partyline/jobs.yaml\n@@ -%d,%d +%d,%d @@\n", min(1, len(old)), len(old), min(1, len(newLines)), len(newLines))
	for _, l := range old {
		fmt.Fprintln(c.out, "-"+jobsText(l))
	}
	for _, l := range newLines {
		fmt.Fprintln(c.out, "+"+jobsText(l))
	}
	return nil
}
func (c *jobsCLI) add() error {
	repo, err := jobsRepoRoot(c.repo)
	if err != nil {
		return err
	}
	coord := jobs.Coordination{Mode: jobs.ModeLocalOnly, TZ: "UTC"}
	n, err := jobsYAML(repo)
	if err == nil {
		if v := jobsMapValue(n.Content[0], "coordination"); v != nil {
			if err := v.Decode(&coord); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if coord.Mode != jobs.ModeLocalOnly {
		return errors.New("only local-only jobs are supported")
	}
	reader := bufio.NewReader(c.in)
	ask := func(label, def string) (string, error) {
		fmt.Fprintf(c.out, "%s [%s]: ", label, jobsText(def))
		s, err := reader.ReadString('\n')
		if err != nil && !(errors.Is(err, io.EOF) && len(s) > 0) {
			return "", fmt.Errorf("%s: %w", label, err)
		}
		s = strings.TrimSpace(s)
		if s == "" {
			s = def
		}
		return s, nil
	}
	var j jobs.Job
	if j.Name, err = ask("Name", ""); err != nil {
		return err
	}
	if n != nil {
		if entries := jobsMapValue(n.Content[0], "jobs"); entries != nil && jobsMapValue(entries, j.Name) != nil {
			return errors.New("job already exists; edit jobs.yaml to change it")
		}
	}
	if j.Prompt, err = ask("Prompt file (repo-relative)", ""); err != nil {
		return err
	}
	trigger, err := ask("Schedule (hourly, daily, weekly, cron) or event:<name>", "daily")
	if err != nil {
		return err
	}
	switch trigger {
	case "hourly":
		j.On.Schedule = "0 * * * *"
	case "daily":
		j.On.Schedule = "0 7 * * *"
	case "weekly":
		j.On.Schedule = "0 7 * * 1"
	default:
		if strings.HasPrefix(trigger, "event:") {
			j.On.Event = strings.TrimPrefix(trigger, "event:")
		} else {
			j.On.Schedule = trigger
		}
	}
	if j.Engine, err = ask("Engine (codex or claude)", "codex"); err != nil {
		return err
	}
	caps, err := ask("Capabilities (write-worktree, network, web-search, full; read-repo is implicit)", "write-worktree, network")
	if err != nil {
		return err
	}
	for _, cap := range strings.Split(caps, ",") {
		j.Capabilities = append(j.Capabilities, jobs.Capability(strings.TrimSpace(cap)))
	}
	mode, err := ask("Mode", "local-only")
	if err != nil {
		return err
	}
	if mode != "local-only" {
		return errors.New("only local-only mode is supported")
	}
	if coord.TZ, err = ask("Timezone", coord.TZ); err != nil {
		return err
	}
	fmt.Fprint(c.out, "Notify (slack or empty) []: ")
	notification, readErr := reader.ReadString('\n')
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return readErr
	}
	fmt.Fprint(c.out, "Keep state between runs (true or false) [false]: ")
	stateText, stateErr := reader.ReadString('\n')
	if stateErr != nil && !errors.Is(stateErr, io.EOF) {
		return stateErr
	}
	if strings.TrimSpace(stateText) != "" {
		j.State, err = strconv.ParseBool(strings.TrimSpace(stateText))
		if err != nil {
			return err
		}
	}
	j.Notify = strings.FieldsFunc(notification, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if err := jobsEngineSupported(jobs.Definition{Coordination: coord, Job: j}); err != nil {
		return err // refused before anything is written
	}
	if j.On.Event != "" {
		fmt.Fprintln(c.out, jobsEventNote)
	}
	askOptional := func(label string) (string, error) {
		fmt.Fprintf(c.out, "%s []: ", label)
		value, err := reader.ReadString('\n')
		if errors.Is(err, io.EOF) {
			err = nil
		}
		return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r"), err
	}
	if j.Description, err = askOptional("Description (one line, up to 200 characters)"); err != nil {
		return err
	}
	if j.Model, err = askOptional("Model (empty for engine default)"); err != nil {
		return err
	}
	return c.edit(repo, func() error { return c.actions.Save(repo, j, coord) })
}
func (c *jobsCLI) done(args []string) error {
	fs := flag.NewFlagSet("jobs done", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	status := fs.String("status", "", "succeeded or failed")
	summary := fs.String("summary", "", "result summary")
	var artifacts []string
	fs.Func("artifact", "worktree-relative artifact (repeatable)", func(path string) error {
		if !filepath.IsLocal(path) {
			return errors.New("artifact escapes worktree")
		}
		artifacts = append(artifacts, path)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("jobs done accepts only --status, --summary and --artifact")
	}
	summarySet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "summary" {
			summarySet = true
		}
	})
	if !summarySet {
		return errors.New("--summary is required")
	}
	token, dir := c.getenv("PTLN_JOB_TOKEN"), c.getenv("PTLN_JOB_RESULT_DIR")
	if token == "" || dir == "" {
		return errors.New("PTLN_JOB_TOKEN and PTLN_JOB_RESULT_DIR are required")
	}
	result := jobs.Result{Token: token, Status: jobs.State(*status), Summary: *summary, Artifacts: artifacts}
	if err := result.Validate(token); err != nil {
		return err
	}
	if err := writeJobsJSON(filepath.Join(dir, "result.json"), result); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Result written.")
	return nil
}

func (c *jobsCLI) notify(args []string) error {
	if len(args) > 0 && args[0] == "--test" {
		return c.notifyCheck(args[1:])
	}
	yes := false
	var id string
	for _, arg := range args {
		if arg == "--yes" {
			yes = true
		} else if id == "" && !strings.HasPrefix(arg, "-") {
			id = arg
		} else {
			return errors.New("usage: ptln jobs notify <run> [--yes]")
		}
	}
	if id == "" {
		return errors.New("usage: ptln jobs notify <run> [--yes]")
	}
	fmt.Fprintln(c.out, jobsResendWarning)
	if !yes {
		if err := c.confirm("notify " + id); err != nil {
			return err
		}
	}
	notifier, ok := c.actions.Runner().(interface {
		deliverNotification(context.Context, string, bool) error
	})
	if !ok {
		return errors.New("notification delivery unsupported by runner")
	}
	if err := notifier.deliverNotification(context.Background(), id, true); err != nil {
		return err
	}
	run, err := c.actions.Runner().Get(id)
	if err == nil {
		c.show(run)
	}
	return err
}
