package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"gopkg.in/yaml.v3"
	"partyline.sh/partyline/internal/jobs"
)

// Form values are plain text, like the other popup forms. Tab moves focus,
// ctrl-u replaces a value, and Enter prepares a review without writing anything.
type jobsTabForm struct {
	values       [12]string // repo, name, prompt, trigger, engine, capabilities, mode, timezone, notify, state, description, model
	field        int
	editing      bool
	coordination jobs.Coordination
	original     jobs.Job // retain limit and catchup, which this form does not edit
}

var jobsFormLabels = [12]string{"Repository", "Name", "Prompt file", "Trigger", "Engine", "Capabilities", "Mode", "Timezone", "Notify (slack or empty)", "State (true or false)", "Description", "Model (empty for default)"}

type jobsTabFormOpened struct {
	generation int
	form       jobsTabForm
	err        error
}
type jobsTabPreview struct {
	generation int
	diff       string
	err        error
}
type jobsTabActionDone struct {
	generation int
	err        error
}

func jobsMachineTZ() string {
	// TZ is the OS timezone override; use it to prefill a new repository.
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	// Go calls the machine zone "Local"; resolve its IANA name where available.
	if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, tz, ok := strings.Cut(p, "zoneinfo/"); ok {
			return tz
		}
	}
	return time.Local.String()
}
func (m jobsTabModel) openForm(edit bool) tea.Cmd {
	return func() tea.Msg {
		f := jobsTabForm{values: [12]string{"", "", "", "daily 07:00", "codex", "write-worktree, network", "local-only", jobsMachineTZ()}, editing: edit}
		var err error
		f.values[0], err = os.Getwd()
		if len(m.rows) > 0 {
			r := m.rows[m.sel]
			if m.screen == 3 {
				r = m.detailRow()
			}
			f.values[0] = r.Repo
			if edit {
				j := r.Def.Job
				f.original = j
				f.coordination = r.Def.Coordination
				caps := make([]string, len(j.Capabilities))
				for i, c := range j.Capabilities {
					caps[i] = string(c)
				}
				trigger := jobsTrigger(j)
				if j.On.Event != "" {
					trigger = "event:" + j.On.Event
				}
				f.values = [12]string{r.Repo, j.Name, j.Prompt, trigger, j.Engine, strings.Join(caps, ","), string(r.Def.Coordination.Mode), r.Def.Coordination.TZ, strings.Join(j.Notify, ","), strconv.FormatBool(j.State), j.Description, j.Model}
				f.field = 2
			}
		}
		// Coordination belongs to the repository, including when it has no rows.
		if err == nil {
			if n, e := jobsYAML(f.values[0]); e == nil {
				if c := jobsMapValue(n.Content[0], "coordination"); c != nil {
					err = c.Decode(&f.coordination)
					f.values[6] = string(f.coordination.Mode)
					f.values[7] = f.coordination.TZ
				} else {
					err = errors.New("jobs.yaml is missing coordination")
				}
			} else if !os.IsNotExist(e) {
				err = e
			}
		}
		return jobsTabFormOpened{m.generation, f, err}
	}
}
func jobsFormTrigger(s string) (jobs.Trigger, error) {
	if strings.HasPrefix(s, "event:") {
		event := strings.TrimPrefix(s, "event:")
		if event == "" {
			return jobs.Trigger{}, errors.New("event name is required")
		}
		return jobs.Trigger{Event: event}, nil
	}
	if s == "hourly" {
		return jobs.Trigger{Schedule: "0 * * * *"}, nil
	}
	parts := strings.Fields(s)
	day := "*"
	clock := ""
	if len(parts) == 2 && parts[0] == "daily" {
		clock = parts[1]
	}
	if len(parts) == 3 && parts[0] == "weekly" {
		days := []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
		for i, d := range days {
			if strings.EqualFold(parts[1], d) {
				day = strconv.Itoa(i)
				clock = parts[2]
			}
		}
	}
	if clock != "" {
		t, err := time.Parse("15:04", clock)
		if err != nil {
			return jobs.Trigger{}, fmt.Errorf("trigger time: use HH:MM: %w", err)
		}
		return jobs.Trigger{Schedule: fmt.Sprintf("%d %d * * %s", t.Minute(), t.Hour(), day)}, nil
	}
	// Keep existing cron expressions editable without discarding their semantics.
	if len(parts) == 5 {
		return jobs.Trigger{Schedule: s}, nil
	}
	return jobs.Trigger{}, errors.New("trigger: use hourly, daily HH:MM, weekly DAY HH:MM, or event:<name>")
}
func (f jobsTabForm) definition() (jobs.Job, jobs.Coordination, error) {
	j := f.original
	j.Description = strings.TrimSpace(f.values[10])
	j.Model = f.values[11]
	j.Name = strings.TrimSpace(f.values[1])
	j.Prompt = strings.TrimSpace(f.values[2])
	j.Engine = strings.TrimSpace(f.values[4])
	j.Notify = strings.FieldsFunc(f.values[8], func(r rune) bool { return r == ',' || r == ' ' })
	if text := strings.TrimSpace(f.values[9]); text != "" {
		var err error
		j.State, err = strconv.ParseBool(text)
		if err != nil {
			return j, f.coordination, fmt.Errorf("state: %w", err)
		}
	} else {
		j.State = false
	}
	j.Capabilities = nil
	for _, c := range strings.FieldsFunc(f.values[5], func(r rune) bool { return r == ',' || r == ' ' }) {
		j.Capabilities = append(j.Capabilities, jobs.Capability(c))
	}
	c := f.coordination
	c.Mode = jobs.Mode(strings.TrimSpace(f.values[6]))
	c.TZ = strings.TrimSpace(f.values[7])
	if c.Mode != jobs.ModeLocalOnly {
		return j, c, errors.New("only local-only jobs are supported")
	}
	var err error
	if j.On, err = jobsFormTrigger(strings.TrimSpace(f.values[3])); err != nil {
		return j, c, err
	}
	return j, c, nil
}

// supported refuses, before Save, a combination the runner would refuse at run time: a saved job
// that can never run is worse than an error now. It runs after the document's own validation, so
// that list of problems (names, engines, prompts) is never hidden behind this one.
func (f jobsTabForm) supported() error {
	j, c, err := f.definition()
	if err != nil {
		return err
	}
	return jobsEngineSupported(jobs.Definition{Coordination: c, Job: j})
}

func (m jobsTabModel) preview() tea.Cmd {
	return func() tea.Msg {
		repo := strings.TrimSpace(m.form.values[0])
		var diff string
		err := func() error {
			root, err := jobsRepoRoot(repo)
			if err != nil {
				return err
			}
			before, err := os.ReadFile(jobsYAMLPath(root))
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			var n *yaml.Node
			if m.modal == "delete" {
				n, err = prepareJobsDelete(root, m.form.values[1])
				if err != nil {
					return err
				}
			} else {
				j, c, e := m.form.definition()
				if e != nil {
					return e
				}
				if !m.form.editing {
					if old, e := jobsYAML(root); e == nil {
						if entries := jobsMapValue(old.Content[0], "jobs"); entries != nil && jobsMapValue(entries, j.Name) != nil {
							return errors.New("job already exists; use e to edit")
						}
					}
				}
				n, err = prepareJobsSave(root, j, c)
				if err != nil {
					return err
				}
				if err := m.form.supported(); err != nil {
					return err
				}
			}
			after, err := yaml.Marshal(n)
			if err != nil {
				return err
			}
			diff = jobsYAMLDiff(before, after)
			return nil
		}()
		return jobsTabPreview{m.generation, diff, err}
	}
}
func (m jobsTabModel) action(fn func() error) tea.Cmd {
	return func() tea.Msg { return jobsTabActionDone{m.generation, fn()} }
}

// The deadline bounds cooperative runner work; Escape cancels it immediately.
func (m *jobsTabModel) runnerAction(fn func(context.Context) error) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	m.cancelAction = cancel
	return m.action(func() error {
		defer cancel()
		return fn(ctx)
	})
}
func (m *jobsTabModel) closeModal() tea.Cmd {
	m.modal = ""
	m.notice = ""
	m.diff = ""
	m.err = nil
	m.generation++
	m.loading = true
	m.pending = false
	return m.load()
}
func (m *jobsTabModel) formKey(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "esc" {
		if m.modal == "review" {
			m.modal = "form"
			m.diff = ""
			m.err = nil
			m.modalScroll = 0
			return nil
		}
		return m.closeModal()
	}
	if m.pending {
		return nil
	}
	if m.modal == "form" {
		if key != "enter" {
			m.err = nil
		}
		switch key {
		case "tab", "down":
			m.form.field = (m.form.field + 1) % len(m.form.values)
		case "shift+tab", "up":
			m.form.field = (m.form.field + len(m.form.values) - 1) % len(m.form.values)
		case "enter":
			m.pending = true
			m.err = nil
			return m.preview()
		case "ctrl+u":
			if !m.form.editing || m.form.field > 1 {
				m.form.values[m.form.field] = ""
			}
		case "backspace":
			if !m.form.editing || m.form.field > 1 {
				r := []rune(m.form.values[m.form.field])
				if len(r) > 0 {
					m.form.values[m.form.field] = string(r[:len(r)-1])
				}
			}
		default:
			if k.Text != "" && (!m.form.editing || m.form.field > 1) && len(m.form.values[m.form.field])+len(k.Text) <= 4096 {
				m.form.values[m.form.field] += k.Text
			}
		}
		return nil
	}
	if key == "up" || key == "k" {
		m.scrollModal(-1)
		return nil
	}
	if key == "down" || key == "j" {
		m.scrollModal(1)
		return nil
	}
	if key == "pgdown" {
		m.scrollModal(max(1, m.h-8))
		return nil
	}
	if key == "pgup" {
		m.scrollModal(-max(1, m.h-8))
		return nil
	}
	if key != "enter" {
		return nil
	}
	if m.err != nil {
		return nil
	}
	if m.modal == "approve" {
		for _, c := range m.target.Def.Job.Capabilities {
			if c == jobs.CapFull {
				m.modal = "full"
				m.modalScroll = 0
				return nil
			}
		}
	}
	m.pending = true
	switch m.modal {
	case "review":
		return m.action(func() error {
			j, c, err := m.form.definition()
			if err != nil {
				return err
			}
			return m.act.Save(strings.TrimSpace(m.form.values[0]), j, c, m.diff)
		})
	case "delete":
		return m.action(func() error { return m.act.Delete(m.form.values[0], m.form.values[1], m.diff) })
	case "approve", "full":
		return m.action(func() error { return m.act.Approve(m.target.Def) })
	case "revoke":
		return m.action(func() error { return m.act.Revoke(m.target.Def.ID()) })
	case "resend":
		return m.runnerAction(func(ctx context.Context) error {
			n, ok := m.act.Runner().(interface {
				deliverNotification(context.Context, string, bool) error
			})
			if !ok {
				return errors.New("notification delivery unsupported by runner")
			}
			return n.deliverNotification(ctx, m.targetRun, true)
		})
	case "stop":
		return m.runnerAction(func(ctx context.Context) error { _, err := m.act.Runner().Stop(ctx, m.targetRun); return err })
	case "accept":
		return m.action(func() error { _, err := m.act.Runner().Accept(m.targetRun); return err })
	}
	m.pending = false
	return nil
}
func (m *jobsTabModel) actionKey(key string) (tea.Cmd, bool) {
	switch key {
	case "n", "e", "a", "r", "p", "s", "A", "x", "N":
		m.notice = ""
	}
	if key == "n" && m.screen == 0 {
		m.generation++
		m.modal = "form"
		m.pending = true
		m.err = nil
		return m.openForm(false), true
	}
	var row jobRow
	if m.tab == 2 && m.screen == 1 && len(m.runs) > 0 {
		m.jobID = m.runs[m.runSel].JobID
	}
	ok := false
	for i, r := range m.rows {
		if (m.screen == 0 && i == m.sel) || (m.screen != 0 && r.Def.ID() == m.jobID) {
			row = r
			ok = len(r.Problems) == 0
			break
		}
	}
	if !ok && (m.screen == 2 || (m.tab == 2 && m.screen == 1 && len(m.runs) > 0)) && (key == "s" || key == "A" || key == "N") {
		ok = true
	}
	if !ok {
		switch key {
		case "e", "a", "r", "p", "s", "A", "x", "N":
			m.notice = "Action unavailable: " + strings.Join(row.Problems, "; ")
			if len(row.Problems) == 0 {
				m.notice = "Action unavailable: no job selected"
			}
			return nil, true
		}
		return nil, false
	}
	m.target = row
	runID := ""
	if row.Active != nil {
		runID = row.Active.ID
	}
	if (m.screen == 1 || m.screen == 3) && len(m.runs) > 0 {
		runID = m.runs[m.runSel].ID
	}
	if m.screen == 2 {
		runID = m.runID
	}
	switch key {
	case "e":
		if m.screen != 0 && m.screen != 3 {
			return nil, false
		}
		m.generation++
		m.modal = "form"
		m.pending = true
		m.err = nil
		return m.openForm(true), true
	case "x": // delete; D is the Boundaries screen
		m.modal = "delete"
		m.form = jobsTabForm{values: [12]string{row.Repo, row.Def.Job.Name}}
		m.generation++
		m.pending = true
		m.err = nil
		m.modalScroll = 0
		return m.preview(), true
	case "a":
		m.modal = "approve"
		if row.Approved {
			m.modal = "revoke"
		}
	case "N":
		m.targetRun = ""
		if m.screen == 3 && len(m.runs) > 0 {
			if jobsDeliveryAttention(m.runs[0]) {
				m.targetRun = m.runs[0].ID
			}
		} else if m.screen == 2 {
			if jobsDeliveryAttention(m.run) {
				m.targetRun = m.run.ID
			}
		} else if m.tab == 2 && m.screen == 1 && len(m.runs) > 0 {
			if jobsDeliveryAttention(m.runs[m.runSel]) {
				m.targetRun = m.runs[m.runSel].ID
			}
		} else {
			for _, run := range jobsRowHistory(row) {
				if jobsDeliveryAttention(run) {
					m.targetRun = run.ID
					break
				}
			}
		}
		if m.targetRun == "" {
			m.notice = "No delivery needs resending"
			return nil, true
		}
		m.modal = "resend"
	case "A":
		m.modal = "accept"
		m.targetRun = runID
	case "r":
		m.generation++
		m.pending = true
		m.err = nil
		return m.runnerAction(func(ctx context.Context) error {
			_, err := m.act.Runner().Start(ctx, row.Def, jobs.StartOptions{Slot: "manual"})
			return err
		}), true
	case "p":
		m.generation++
		m.pending = true
		m.err = nil
		return m.action(func() error { return m.act.SetPaused(row.Def.ID(), !row.Paused) }), true
	case "s":
		if m.screen == 2 && m.run.State.Terminal() {
			m.notice = "Run has ended; nothing to stop"
			return nil, true
		}
		if m.live && m.screen == 2 {
			m.modal = "stop"
			m.targetRun = runID
			m.generation++
			m.err = nil
			m.modalScroll = 0
			return nil, true
		}
		m.generation++
		m.pending = true
		m.err = nil
		return m.runnerAction(func(ctx context.Context) error { _, err := m.act.Runner().Stop(ctx, runID); return err }), true
	default:
		return nil, false
	}
	m.generation++
	m.err = nil
	m.modalScroll = 0
	return nil, true
}

func (m jobsTabModel) modalLines() ([]string, string) {
	var body []string
	hint := "↑↓ scroll · enter confirm · esc back"
	switch m.modal {
	case "form":
		hint = "tab fields · ctrl-u clear · enter review · esc cancel"
		for i, label := range jobsFormLabels {
			mark := "  "
			if i == m.form.field {
				mark = "> "
			}
			suffix := ""
			if m.form.editing && i < 2 {
				suffix = " (fixed)"
			}
			body = append(body, ansix.Truncate(mark+label+": "+jobsText(m.form.values[i])+suffix, max(1, m.w-4), "…"))
		}
		if strings.HasPrefix(strings.TrimSpace(m.form.values[3]), "event:") {
			body = append(body, jobsEventNote)
		}
		body = append(body, "Triggers: hourly | daily HH:MM | weekly DAY HH:MM", "DAY: sun mon tue wed thu fri sat", "event:<name>: loop.accepted, loop.ready, loop.pr_ready,", "pr.merged, session.idle, chat.message", "Capabilities: read-repo, write-worktree, network, web-search, full", "Timezone and mode apply to all jobs in this repository.")
	case "review", "delete":
		body = []string{"Review jobs.yaml diff. Enter confirms; Esc goes back."}
		if m.modal == "delete" {
			body = append(body, "Delete job: "+jobsText(m.form.values[1]))
		}
		body = append(body, strings.Split(m.diff, "\n")...)
	case "approve", "full", "revoke":
		body = []string{"Job: " + jobsText(m.target.Def.Job.Name), "Exact definition hash:", m.target.Def.Hash(), "Requested capabilities:"}
		if len(m.target.Def.Job.Capabilities) == 0 {
			body = append(body, "read-repo (implicit)")
		}
		for _, c := range m.target.Def.Job.Capabilities {
			body = append(body, string(c))
		}
		if len(m.target.Def.Job.Notify) > 0 {
			body = append(body, "Notify: "+strings.Join(m.target.Def.Job.Notify, ", "))
		}
		if m.modal == "full" {
			body = append(body, "", "Confirm full access again: bypass sandbox and approvals.", "Enter explicitly authorises full access on this machine.")
		} else if m.modal == "revoke" {
			body = append(body, "Enter revokes approval on this machine.")
		} else {
			body = append(body, "Enter approves this exact definition on this machine.")
		}
	case "stop":
		body = []string{"Run: " + jobsText(m.targetRun), "Stop this run? Enter confirms; Esc cancels."}
	case "resend":
		body = []string{"Run: " + jobsText(m.targetRun), jobsResendWarning, "Enter confirms resend; Esc cancels."}
	case "accept":
		body = []string{"Run: " + jobsText(m.targetRun), "Termination was not proven.", "Processes may still be running.", "Accept explicitly releases this job's lock.", "Enter confirms Accept; Esc cancels."}
	}
	// Wrap, then scroll within the available viewport, including validation errors.
	var wrapped []string
	if m.err != nil {
		wrapped = append(wrapped, jobsTabLines("Error: "+m.err.Error(), m.w-4)...)
	}
	for _, line := range body {
		wrapped = append(wrapped, jobsTabLines(line, m.w-4)...)
	}
	return wrapped, hint
}
func (m *jobsTabModel) scrollModal(n int) {
	lines, _ := m.modalLines()
	m.modalScroll = max(0, min(m.modalScroll+n, max(0, len(lines)-max(0, m.h-6-len(m.overviewHeader())))))
}
func (m jobsTabModel) modalView() tea.View {
	wrapped, hint := m.modalLines()
	room := max(0, m.h-6-len(m.overviewHeader()))
	off := min(m.modalScroll, max(0, len(wrapped)-room))
	if m.modal == "form" && m.err == nil {
		off = max(0, m.form.field-room+1)
	}
	st := gateStyle{m.theme}
	lines := append(m.overviewHeader(), strings.Split(st.heading("Jobs / "+m.modal, max(1, m.w-4)), "\n")...)
	lines = append(lines, "")
	lines = append(lines, wrapped[off:min(len(wrapped), off+room)]...)
	for len(lines) < m.h-3 {
		lines = append(lines, "")
	}
	if m.pending {
		hint = "Working…"
	}
	lines = append(lines, hint)
	return m.frame(lines)
}

// jobsEventNote is shown wherever an event trigger is chosen: event jobs are saved and approvable,
// but nothing dispatches events yet, so they never run on their own.
const jobsEventNote = "Note: event triggers are saved but not dispatched yet; this job will not run on its own."
