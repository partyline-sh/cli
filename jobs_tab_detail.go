package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

const jobsDetailFileLimit = 256 * 1024

type jobsMemoryFile struct {
	name  string
	size  int64
	saved time.Time
}
type jobsDetail struct {
	artifacts, items           []string
	files                      []jobsMemoryFile
	memoryError                string
	previous, mode, text, note string
	pick, offset, scroll       int
}
type jobsDetailRead struct {
	generation int
	text       string
}

// Root confines reads even if a file is replaced by a symlink between listing and opening.
func jobsDetailReadFile(dir, name string) string {
	return jobsDetailReadBounded(dir, name, jobsDetailFileLimit, "256 KiB")
}
func jobsDetailReadArtifact(path string) string {
	return jobsDetailReadBounded(filepath.Dir(path), filepath.Base(path), jobsArtifactLimit, "32 MiB")
}
func jobsDetailReadBounded(dir, name string, limit int, label string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "File unavailable: " + err.Error()
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "File unavailable: " + err.Error()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "File unavailable: " + err.Error()
	}
	if !info.Mode().IsRegular() {
		return "File unavailable: not a regular file."
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "File unavailable: " + err.Error()
	}
	cut := len(b) > limit
	if cut {
		b = b[:limit]
	}
	text := ansix.Strip(strings.ToValidUTF8(string(b), "�"))
	if cut {
		text += "\n[Truncated: showing at most " + label + ".]"
	}
	return text
}
func (m jobsTabModel) detailRow() jobRow {
	for _, row := range m.rows {
		if row.Def.ID() == m.jobID {
			return row
		}
	}
	return jobRow{}
}
func (m jobsTabModel) loadJobDetail(runs []jobs.Run) jobsDetail {
	d := m.detail
	d.artifacts, d.items, d.files, d.memoryError = nil, nil, nil, ""
	if len(runs) > 0 && runs[0].Result != nil {
		d.artifacts = append(d.artifacts, runs[0].Result.Artifacts...)
		for _, path := range d.artifacts {
			if strings.EqualFold(filepath.Ext(path), ".md") {
				d.items = jobsDetailHeadings(jobsDetailReadArtifact(path))
				break
			}
		}
	}
	if m.detailRow().Def.Job.State && m.act != nil {
		if runner, ok := m.act.Runner().(*localJobsRunner); ok {
			dir := filepath.Join(runner.stateDir(m.jobID), "current")
			root, err := os.OpenRoot(dir)
			if os.IsNotExist(err) {
				return d
			}
			if err != nil {
				d.memoryError = err.Error()
				return d
			}
			defer root.Close()
			for _, owner := range []string{"agent", "human"} {
				err := fs.WalkDir(root.FS(), owner, func(path string, entry fs.DirEntry, err error) error {
					if os.IsNotExist(err) {
						return nil
					}
					if err != nil {
						return err
					}
					if entry.IsDir() {
						return nil
					}
					info, err := entry.Info()
					if err != nil {
						return err
					}
					if !info.Mode().IsRegular() {
						return nil
					}
					d.files = append(d.files, jobsMemoryFile{path, info.Size(), info.ModTime()})
					return nil
				})
				if err != nil {
					d.memoryError = err.Error()
				}
			}
		} else {
			d.memoryError = "Memory unavailable for this runner."
		}
	}
	return d
}
func (m jobsTabModel) detailRead(memory bool, i int) tea.Cmd {
	return func() tea.Msg {
		text := "No stored artifact."
		if memory && i >= 0 && i < len(m.detail.files) {
			if runner, ok := m.act.Runner().(*localJobsRunner); ok {
				text = jobsDetailReadFile(filepath.Join(runner.stateDir(m.jobID), "current"), m.detail.files[i].name)
			}
		} else if !memory && i >= 0 && i < len(m.detail.artifacts) {
			path := m.detail.artifacts[i]
			text = jobsDetailReadArtifact(path)
		}
		return jobsDetailRead{m.generation, text}
	}
}
func (m jobsTabModel) feedback() tea.Cmd {
	return m.action(func() error {
		item := m.detail.items[m.detail.pick]
		// The first token is the item ID when a heading begins with one. Otherwise
		// retain the full heading; no job-specific state schema is interpreted.
		item = jobsDetailItemID(item)
		b, err := json.Marshal(struct {
			Item string    `json:"item"`
			Note string    `json:"note"`
			At   time.Time `json:"at"`
		}{item, m.detail.note, time.Now().UTC()})
		if err != nil {
			return err
		}
		f, err := os.CreateTemp("", "jobs-feedback-*.jsonl")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(append(b, '\n'))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		c := jobsCLI{actions: m.act, out: io.Discard}
		return c.state([]string{m.jobID, "--add", "feedback.jsonl", f.Name(), "--append"})
	})
}
func (m *jobsTabModel) jobDetailKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	key := k.String()
	d := &m.detail
	if d.mode != "" {
		if key == "esc" {
			if d.mode == "view" && d.previous != "" {
				d.mode, d.previous = d.previous, ""
				d.offset = 0
				return nil, true
			}
			d.mode = ""
			d.offset = 0
			m.generation++
			m.loading = true
			return m.load(), true
		}
		switch d.mode {
		case "view":
			switch key {
			case "up", "k":
				d.offset = max(0, d.offset-1)
			case "down", "j":
				d.offset++
			case "pgup":
				d.offset = max(0, d.offset-max(1, m.h-8))
			case "pgdown":
				d.offset += max(1, m.h-8)
			}
			room := max(1, m.h-len(m.overviewHeader())-6)
			d.offset = min(d.offset, max(0, len(jobsTabLines(d.text, max(1, m.w-4)))-room))
		case "note":
			switch key {
			case "enter":
				if strings.TrimSpace(d.note) == "" {
					return nil, true
				}
				m.generation++
				m.pending = true
				cmd := m.feedback()
				d.mode = ""
				return cmd, true
			case "backspace":
				if len(d.note) > 0 {
					_, n := utf8.DecodeLastRuneInString(d.note)
					d.note = d.note[:len(d.note)-n]
				}
			case "ctrl+u":
				d.note = ""
			default:
				if k.Text != "" && utf8.RuneCountInString(d.note+k.Text) <= 1000 {
					d.note += k.Text
				}
			}
		default:
			count := len(d.artifacts)
			if d.mode == "memory" {
				count = len(d.files)
			}
			if d.mode == "items" {
				count = len(d.items)
			}
			switch key {
			case "up", "k":
				d.pick = max(0, d.pick-1)
			case "down", "j":
				d.pick = min(max(0, count-1), d.pick+1)
			case "enter":
				if count == 0 {
					return nil, true
				}
				if d.mode == "items" {
					d.mode = "note"
					d.note = ""
					return nil, true
				}
				memory := d.mode == "memory"
				d.previous = d.mode
				d.mode = "view"
				d.text = "Loading…"
				m.generation++
				return m.detailRead(memory, d.pick), true
			}
		}
		return nil, true
	}
	switch key {
	case "b":
		d.pick = 0
		for i, path := range d.artifacts {
			if strings.EqualFold(filepath.Ext(path), ".md") {
				d.pick = i
				break
			}
		}
		if len(d.artifacts) > 1 {
			d.mode = "artifacts"
			return nil, true
		}
		d.mode = "view"
		d.previous = ""
		d.text = "Loading…"
		m.generation++
		return m.detailRead(false, d.pick), true
	case "m":
		if m.detailRow().Def.Job.State {
			d.mode = "memory"
			d.pick = 0
		}
		return nil, true
	case "f":
		if m.detailRow().Def.Job.State {
			d.mode = "items"
			d.pick = 0
		}
		return nil, true
	case "enter":
		if len(m.runs) == 0 {
			return nil, true
		}
		m.openRun(m.runs[m.runSel], 3)
		m.generation++
		m.loading = true
		return m.load(), true
	case "up", "k":
		m.runSel = max(0, m.runSel-1)
		return nil, true
	case "down", "j":
		m.runSel = min(max(0, len(m.runs)-1), m.runSel+1)
		return nil, true
	case "pgup":
		d.scroll = max(0, d.scroll-max(1, m.h-8))
		return nil, true
	case "pgdown":
		_, limit := m.renderJobDetail()
		d.scroll = min(limit, d.scroll+max(1, m.h-8))
		return nil, true
	}
	return nil, false
}
func (m jobsTabModel) jobDetailView() tea.View {
	view, _ := m.renderJobDetail()
	return view
}
func (m jobsTabModel) renderJobDetail() (tea.View, int) {
	if m.detail.mode == "" {
		return m.designedDetailLayout()
	}
	row, d := m.detailRow(), m.detail
	width := max(1, m.w-4)
	st := gateStyle{m.theme}
	lines := append(m.overviewHeader(), st.heading("Jobs / "+jobsPlain(row.Def.Job.Name), width))
	var left []string
	if d.mode != "" {
		switch d.mode {
		case "view":
			body := jobsTabLines(d.text, width)
			room := max(1, m.h-len(lines)-5)
			off := min(d.offset, max(0, len(body)-room))
			left = body[off:min(len(body), off+room)]
		case "note":
			left = []string{"Feedback for " + jobsPlain(d.items[d.pick]), jobsPlain(d.note), "Enter saves · Esc cancels"}
		default:
			title, entries := "Artifacts", d.artifacts
			if d.mode == "memory" {
				title = "Memory · read-only"
				entries = nil
				for _, f := range d.files {
					entries = append(entries, fmt.Sprintf("%s · %d bytes", f.name, f.size))
				}
			}
			if d.mode == "items" {
				title = "Pick an item for feedback"
				entries = d.items
			}
			left = []string{title}
			if len(entries) == 0 {
				left = append(left, "No items available.")
			}
			room := max(1, m.h-len(lines)-7)
			start := d.pick / room * room
			for i := start; i < len(entries) && i < start+room; i++ {
				prefix := "  "
				if i == d.pick {
					prefix = "> "
				}
				left = append(left, ansix.Truncate(prefix+jobsPlain(entries[i]), width, "…"))
			}
		}

	}
	wrap := func(in []string, w int) []string {
		var out []string
		for _, s := range in {
			out = append(out, strings.Split(ansix.Hardwrap(s, w, true), "\n")...)
		}
		return out
	}
	var body []string
	body = wrap(left, width)
	room := max(1, m.h-len(lines)-5)
	if m.err != nil || m.notice != "" {
		room = max(1, room-1)
	}
	off := min(d.scroll, max(0, len(body)-room))
	if d.mode != "" {
		off = 0
	}
	lines = append(lines, body[off:min(len(body), off+room)]...)
	if m.err != nil {
		lines = append(lines, "Error: "+jobsPlain(m.err.Error()))
	} else if m.notice != "" {
		lines = append(lines, jobsPlain(m.notice))
	}
	for len(lines) < m.h-4 {
		lines = append(lines, "")
	}
	hint := "b briefing · e edit · N resend · ↑↓ history · Enter run"
	if row.Def.Job.State {
		hint = "b briefing · f feedback · m memory · e edit · N resend"
	}
	if d.mode != "" {
		hint = "↑↓/jk move · PgUp/PgDn scroll · Enter open · Esc back"
	}
	lines = append(lines, ansix.Truncate(hint, width, "…"), "PgUp/PgDn page · esc back · q close")
	return m.frame(lines), max(0, len(body)-room)
}

func jobsDetailDuration(r jobs.Run, now time.Time) string {
	if r.Started.IsZero() || (r.Ended.IsZero() && r.State.Terminal()) {
		return "-"
	}
	end := r.Ended
	if end.IsZero() {
		end = now
	}
	duration := end.Sub(r.Started)
	if duration < 0 {
		duration = 0
	}
	return duration.Round(time.Second).String()
}

// ATX headings are structural Markdown, independent of the producing job.
func jobsDetailHeadings(text string) []string {
	var headings []string
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) > 3 {
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == marker {
				n++
			}
			if fence == "" {
				fence = trimmed[:n]
			} else if marker == fence[0] && n >= len(fence) && strings.TrimSpace(trimmed[n:]) == "" {
				fence = ""
			}
			continue
		}
		if fence != "" || !strings.HasPrefix(trimmed, "###") {
			continue
		}
		tail := strings.TrimPrefix(trimmed, "###")
		if tail != "" && tail[0] != ' ' && tail[0] != '\t' {
			continue
		}
		heading := strings.TrimSpace(tail)
		// A closing hash sequence is syntax only when separated by whitespace.
		if end := strings.TrimRight(heading, "#"); len(end) < len(heading) && strings.HasSuffix(end, " ") {
			heading = strings.TrimSpace(end)
		}
		if heading != "" {
			headings = append(headings, heading)
		}
	}
	return headings
}
func jobsDetailItemID(heading string) string {
	fields := strings.Fields(heading)
	if len(fields) == 0 {
		return heading
	}
	first := fields[0]
	if strings.ContainsAny(first, "0123456789") || strings.HasPrefix(first, "[") && strings.HasSuffix(first, "]") || strings.HasPrefix(first, "`") && strings.HasSuffix(first, "`") || strings.HasSuffix(first, ":") {
		return strings.Trim(first, "[]`:. ")
	}
	return heading
}
