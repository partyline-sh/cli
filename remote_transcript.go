package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const transcriptTextLimit = 8192
const transcriptSnapshotLimit = 48 * 1024

type transcriptTool struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Status string `json:"status"`
	id     string
	// safe is the target the search index may keep (searchToolTarget); set only when asked for.
	safe string
}
type transcriptEntry struct {
	Role  string           `json:"role"`
	Text  string           `json:"text"`
	Tools []transcriptTool `json:"tools"`
	// at is the file offset of the line that last changed this turn: where it was added, or a
	// later tool result. Files only grow, so it is the same after a host restart.
	at int64
	// when is the timestamp its line carries, as written; the search index reads it.
	when string
}

// An unreasonable ID cannot be safely correlated. Do not truncate into collisions.
func transcriptToolID(id string) string {
	if len(id) > 512 {
		return ""
	}
	return id
}

func transcriptCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[:limit]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "\n[cut]"
}

// Only exact native IDs are evidence of identity. In particular a new-* launcher
// key is not a conversation ID; guessing from mtime risks exporting another chat.
func transcriptSession(key, engine string, sessions []aiSession) *aiSession {
	if key == "" || strings.HasPrefix(key, "new-") || (engine != "claude" && engine != "codex") {
		return nil
	}
	var match *aiSession
	for i := range sessions {
		s := &sessions[i]
		if s.ID == key && s.Tool == engine {
			if match != nil && match.storePath != s.storePath {
				return nil
			}
			match = s
		}
	}
	if match == nil {
		return nil
	}
	copy := *match
	return &copy
}

func remoteTranscript(topic string) (any, error) {
	inventory, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		return nil, err
	}
	pane := strings.TrimPrefix(topic, "transcript:")
	for _, row := range inventory.([]map[string]string) {
		if row["pane"] != pane {
			continue
		}
		if row["detected"] == "true" {
			return detectedTranscript(pane, row["agentTarget"])
		}
		if row["engine"] == "opencode" {
			return opencodePaneEntries(pane)
		}
		if row["key"] == "" || strings.HasPrefix(row["key"], "new-") || (row["engine"] != "claude" && row["engine"] != "codex") {
			return nil, nil
		}
		s := remoteTranscriptOutside(locateTranscript(row["key"], row["engine"]))
		if s == nil {
			return nil, nil
		}
		return cachedTranscript(s.storePath, s.Tool)
	}
	return nil, errors.New("pane unavailable")
}

// Discovery walks engine stores, so share it across peers and polls. A short
// bounded cache also retries absent files without scanning every 500ms.
var transcriptLocations = struct {
	sync.Mutex
	entries map[string]transcriptLocation
}{entries: make(map[string]transcriptLocation)}

type transcriptLocation struct {
	session *aiSession
	checked time.Time
}

func locateTranscript(key, engine string) *aiSession {
	roots := loadSessionRoots()
	cacheKey := engine + ":" + key
	for _, r := range roots {
		cacheKey += "\x00" + r.Home
	}
	transcriptLocations.Lock()
	defer transcriptLocations.Unlock()
	now := time.Now()
	location, ok := transcriptLocations.entries[cacheKey]
	ttl := 30 * time.Second
	if location.session == nil {
		ttl = 2 * time.Second
	}
	if ok && now.Sub(location.checked) < ttl {
		if location.session == nil {
			return nil
		}
		if _, err := os.Stat(location.session.storePath); err == nil {
			return location.session
		}
	}
	var sessions []aiSession
	for _, root := range roots {
		if engine == "claude" {
			sessions = append(sessions, claudeSessions(root.Home)...)
		} else {
			sessions = append(sessions, codexSessions(root.Home)...)
		}
	}
	session := transcriptSession(key, engine, sessions)
	if len(transcriptLocations.entries) >= 8 {
		var oldest string
		for k, l := range transcriptLocations.entries {
			if oldest == "" || l.checked.Before(transcriptLocations.entries[oldest].checked) {
				oldest = k
			}
		}
		delete(transcriptLocations.entries, oldest)
	}
	transcriptLocations.entries[cacheKey] = transcriptLocation{session: session, checked: now}
	return session
}

func transcriptTarget(name string, raw json.RawMessage) string {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	var keys []string
	switch name {
	case "Bash", "shell", "shell_command", "exec_command":
		keys = []string{"command", "cmd"}
	case "Read", "Edit", "Write":
		keys = []string{"file_path", "path"}
	}
	for _, key := range keys {
		var value string
		if json.Unmarshal(args[key], &value) == nil {
			return transcriptCut(value, 512)
		}
		var parts []string
		if json.Unmarshal(args[key], &parts) == nil && len(parts) > 0 {
			return transcriptCut(strings.Join(parts, " "), 512)
		}
	}
	// Preserve argument order for less common tools.
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err := decoder.Token(); err != nil {
		return ""
	}
	for decoder.More() {
		if _, err := decoder.Token(); err != nil {
			break
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			break
		}
		var text string
		if json.Unmarshal(value, &text) == nil {
			return transcriptCut(text, 512)
		}
	}

	return ""
}

var transcriptExit = regexp.MustCompile(`(?im)^(?:exit code|process exited with code)[ \t]*:?[ \t]*(-?[0-9]+)`)

func transcriptOutputStatus(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		s = string(raw)
	}
	var output struct {
		ExitCode *int `json:"exit_code"`
		Metadata struct {
			ExitCode *int `json:"exit_code"`
		} `json:"metadata"`
	}
	if json.Unmarshal([]byte(s), &output) == nil {
		code := output.ExitCode
		if code == nil {
			code = output.Metadata.ExitCode
		}
		if code != nil {
			if *code != 0 {
				return "error"
			}
			return "ok"
		}
	}
	if m := transcriptExit.FindStringSubmatch(s); len(m) > 1 && m[1] != "0" {
		return "error"
	}
	return "ok"
}

// Scan incrementally in memory: only the last 200 entries and their tool IDs
// survive. Oversized physical lines are refused locally, never sent unbounded.
// Each active file retains a bounded parser window and a complete-line offset.
// Appends read only the suffix; rotation or truncation starts a fresh window.
var transcriptCache = struct {
	sync.Mutex
	files map[string]*transcriptCursor
}{files: make(map[string]*transcriptCursor)}

type transcriptCursor struct {
	info    os.FileInfo
	offset  int64
	entries []transcriptEntry
	used    time.Time
	// Index state: every turn's line offset, the in-memory window's per-turn versions, and a
	// random epoch so versions from an earlier view of the file are never mistaken for these.
	count   int
	offsets []int64
	epoch   string
	version uint64
	vers    []uint64
	sums    []uint64
	// conversation names the file's contents; settled once its first line is complete.
	conversation string
	head         []byte
	settled      bool
	// oc is set for an opencode session, whose turns come from a database, not from this file.
	oc *opencodeCursor
}

func cachedTranscript(path, engine string) ([]transcriptEntry, error) {
	transcriptCache.Lock()
	defer transcriptCache.Unlock()
	cursor, err := loadTranscriptCursor(path, engine)
	if err != nil {
		return nil, err
	}
	return boundTranscript(cursor.entries), nil
}

// loadTranscriptCursor brings a file's cursor up to date. The caller holds transcriptCache.
func loadTranscriptCursor(path, engine string) (*transcriptCursor, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	cursor := transcriptCache.files[path]
	if cursor == nil || !os.SameFile(cursor.info, info) || info.Size() < cursor.info.Size() || info.Size() == cursor.info.Size() && !info.ModTime().Equal(cursor.info.ModTime()) ||
		info.Size() != cursor.offset && cursor.rewritten(f) {
		cursor = &transcriptCursor{info: info, epoch: transcriptEpoch()}
	}
	if !cursor.settled {
		cursor.conversation, cursor.head, cursor.settled = transcriptConversation(path, info, f)
	}
	if info.Size() != cursor.offset {
		if _, err = f.Seek(cursor.offset, io.SeekStart); err != nil {
			return nil, err
		}
		oldDropped, oldVers, oldSums := cursor.count-len(cursor.entries), cursor.vers, cursor.sums
		count, offsets := cursor.count, cursor.offsets
		entries, consumed, err := parseTranscriptWith(io.LimitReader(f, info.Size()-cursor.offset), engine, cursor.entries, transcriptParse{
			limit: 200, base: cursor.offset,
			added: func(start int64) { count++; offsets = append(offsets, start) },
		})
		if err != nil {
			delete(transcriptCache.files, path)
			return nil, err
		}
		cursor.entries, cursor.count, cursor.offsets = entries, count, offsets
		cursor.offset += consumed
		cursor.reversion(oldDropped, oldVers, oldSums)
	}
	cursor.info = info
	cursor.used = time.Now()
	if len(transcriptCache.files) >= 8 && transcriptCache.files[path] == nil {
		var oldest string
		for key, c := range transcriptCache.files {
			if oldest == "" || c.used.Before(transcriptCache.files[oldest].used) {
				oldest = key
			}
		}
		delete(transcriptCache.files, oldest)
	}
	transcriptCache.files[path] = cursor
	return cursor, nil
}

func boundTranscript(entries []transcriptEntry) []transcriptEntry {
	total := 2
	sizes := make([]int, len(entries))
	for i, e := range entries {
		b, _ := json.Marshal(e)
		sizes[i] = len(b) + 1
		total += sizes[i]
	}
	start := 0
	for total > transcriptSnapshotLimit && start < len(entries) {
		total -= sizes[start]
		start++
	}
	entries = entries[start:]

	if entries == nil {
		return []transcriptEntry{}
	}
	return entries
}

func readTranscript(r io.Reader, engine string) ([]transcriptEntry, error) {
	entries, _, err := parseTranscript(r, engine, nil)
	return boundTranscript(entries), err
}
func parseTranscript(r io.Reader, engine string, entries []transcriptEntry) ([]transcriptEntry, int64, error) {
	return parseTranscriptWith(r, engine, entries, transcriptParse{limit: 200})
}

// transcriptParse bounds a parse and reports where each kept turn starts, so an index can
// later seek straight to any turn without reading the file from the beginning.
type transcriptParse struct {
	limit    int               // turns kept in memory; older ones are dropped from the front
	base     int64             // file offset the reader starts at
	added    func(start int64) // called once per turn, in order, with its line's file offset
	fullText bool              // mailbox ingestion preserves message text and ignores tool-only rows
	// The search index's: cwd is called with every working folder a line records, and safe
	// fills each tool's safe target.
	cwd  func(dir string)
	safe bool
}

func parseTranscriptWith(r io.Reader, engine string, entries []transcriptEntry, opt transcriptParse) ([]transcriptEntry, int64, error) {
	var line int64
	var when string

	if engine != "claude" && engine != "codex" {
		return nil, 0, errors.New("no transcript parser")
	}
	if entries == nil {
		entries = make([]transcriptEntry, 0, min(opt.limit, 200))
	}
	result := func(id, status string) {
		for i := range entries {
			for j := range entries[i].Tools {
				if entries[i].Tools[j].id == id && id != "" && entries[i].Tools[j].Status != status {
					entries[i].Tools[j].Status = status
					entries[i].at = opt.base + line
				}
			}
		}
	}
	add := func(e transcriptEntry) {
		e.when = when
		if opt.fullText {
			if e.Role == "user" && (engine == "codex" && mailboxCodexMeta(e.Text) || engine == "claude" && isBoilerplateTitle(strings.TrimSpace(e.Text))) {
				return
			}
			if e.Text != "" {
				entries = append(entries, e)
			}
			return
		}
		e.Text = transcriptCut(e.Text, transcriptTextLimit)
		// Bound escaped JSON too, so one unusual entry cannot evict itself.
		for {
			b, _ := json.Marshal(e)
			if len(b) <= 24*1024 {
				break
			}
			if len(e.Tools) > 0 {
				e.Tools = e.Tools[:len(e.Tools)-1]
				e.Text = transcriptCut(e.Text, 4096) + "\n[tools cut]"
			} else {
				e.Text = transcriptCut(e.Text, 4096)
				break
			}
		}
		if len(entries) == opt.limit {
			copy(entries, entries[1:])
			entries = entries[:opt.limit-1]
		}
		e.at = opt.base + line
		entries = append(entries, e)
		if opt.added != nil {
			opt.added(opt.base + line)
		}
	}
	lines := transcriptLines{r: bufio.NewReaderSize(r, 64*1024)}
	for lines.next() {
		line = lines.start
		var event struct {
			Type      string          `json:"type"`
			Cwd       string          `json:"cwd"`
			Timestamp string          `json:"timestamp"`
			Message   json.RawMessage `json:"message"`
			Payload   json.RawMessage `json:"payload"`
			// Claude Code's provenance for a user row: who put it there.
			PromptSource string `json:"promptSource"`
			IsMeta       bool   `json:"isMeta"`
			Origin       struct {
				Kind string `json:"kind"`
			} `json:"origin"`
		}
		if json.Unmarshal(lines.line, &event) != nil {
			continue
		}
		when = event.Timestamp
		if opt.cwd != nil {
			if dir := event.Cwd; dir != "" {
				opt.cwd(dir)
			} else if engine == "codex" && (event.Type == "turn_context" || event.Type == "session_meta") {
				var at struct {
					Cwd string `json:"cwd"`
				}
				if json.Unmarshal(event.Payload, &at) == nil && at.Cwd != "" {
					opt.cwd(at.Cwd)
				}
			}
		}
		safe := func(name string, raw json.RawMessage) string {
			if !opt.safe {
				return ""
			}
			return searchToolTarget(name, raw)
		}
		if engine == "claude" {
			var msg struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(event.Message, &msg) != nil {
				continue
			}
			e := transcriptEntry{Role: msg.Role, Tools: []transcriptTool{}}
			var text string
			if json.Unmarshal(msg.Content, &text) == nil {
				e.Text = text
			} else {
				var blocks []struct {
					Type   string          `json:"type"`
					Text   string          `json:"text"`
					ID     string          `json:"id"`
					Name   string          `json:"name"`
					Input  json.RawMessage `json:"input"`
					ToolID string          `json:"tool_use_id"`
					Error  bool            `json:"is_error"`
				}
				if json.Unmarshal(msg.Content, &blocks) != nil {
					continue
				}
				var texts []string
				toolsCut := false
				for _, b := range blocks {
					switch b.Type {
					case "text":
						texts = append(texts, b.Text)
					case "tool_use":
						if len(e.Tools) < 32 {
							e.Tools = append(e.Tools, transcriptTool{Name: transcriptCut(b.Name, 128), Target: transcriptTarget(b.Name, b.Input), Status: "running", id: transcriptToolID(b.ID), safe: safe(b.Name, b.Input)})
						} else {
							toolsCut = true
						}
					case "tool_result":
						status := "ok"
						if b.Error {
							status = "error"
						}
						result(b.ToolID, status)
					}
				}
				e.Text = strings.Join(texts, "\n")
				if toolsCut && !opt.fullText {
					e.Text += "\n[tools cut]"
				}
			}
			if e.Role == "user" {
				switch {
				case event.IsMeta || event.PromptSource == "system" || event.Origin.Kind != "" && event.Origin.Kind != "human":
					// Written by Claude Code, not typed: task notices, continuations, peer messages.
					// Tool results on the row were already applied above.
					e.Text = ""
				case event.PromptSource == "" && event.Origin.Kind == "":
					// Older rows carry no provenance; drop a row that is nothing but task notices.
					if claudeTaskNotice.MatchString(e.Text) {
						e.Text = ""
					}
					e.Text = claudeUserText(e.Text)
				default:
					e.Text = claudeUserText(e.Text)
				}
			}
			if (e.Role == "user" || e.Role == "assistant") && (e.Text != "" || len(e.Tools) > 0) {
				add(e)
			}
		} else if event.Type == "response_item" {
			var item struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				Name      string          `json:"name"`
				Arguments string          `json:"arguments"`
				CallID    string          `json:"call_id"`
				Output    json.RawMessage `json:"output"`
			}
			if json.Unmarshal(event.Payload, &item) != nil {
				continue
			}
			switch item.Type {
			case "message":
				if item.Role == "user" || item.Role == "assistant" {
					var texts []string
					for _, b := range item.Content {
						if b.Type == "input_text" || b.Type == "output_text" || b.Type == "text" {
							texts = append(texts, b.Text)
						}
					}
					if len(texts) > 0 {
						add(transcriptEntry{Role: item.Role, Text: strings.Join(texts, "\n"), Tools: []transcriptTool{}})
					}
				}
			case "function_call":
				add(transcriptEntry{Role: "assistant", Tools: []transcriptTool{{Name: transcriptCut(item.Name, 128), Target: transcriptTarget(item.Name, json.RawMessage(item.Arguments)), Status: "running", id: transcriptToolID(item.CallID), safe: safe(item.Name, json.RawMessage(item.Arguments))}}})
			case "function_call_output":
				result(item.CallID, transcriptOutputStatus(item.Output))
			}
		}
	}
	if lines.err != nil {
		return nil, lines.consumed, lines.err
	}
	return entries, lines.consumed, nil
}

// transcriptLineLimit bounds one event held in memory. Longer events (an inline image, a huge
// tool output) are skipped whole rather than failing the transcript: one bad line used to make
// every later poll fail, so the phone never saw that session at all.
const transcriptLineLimit = 8 * 1024 * 1024

// transcriptLines yields complete lines. A partial last line is left unconsumed, because a
// writer may be halfway through it; the next poll reads it again.
type transcriptLines struct {
	r        *bufio.Reader
	line     []byte
	buf      []byte
	start    int64
	consumed int64
	err      error
}

func (l *transcriptLines) next() bool {
	var size int64
	skip := false
	l.buf = l.buf[:0]
	for {
		chunk, err := l.r.ReadSlice('\n')
		size += int64(len(chunk))
		switch {
		case err == bufio.ErrBufferFull:
			if !skip && len(l.buf)+len(chunk) <= transcriptLineLimit {
				l.buf = append(l.buf, chunk...)
			} else {
				skip, l.buf = true, l.buf[:0]
			}
			continue
		case err == io.EOF:
			return false
		case err != nil:
			l.err = err
			return false
		}
		l.start = l.consumed
		l.consumed += size
		if skip || len(l.buf)+len(chunk) > transcriptLineLimit {
			size, skip, l.buf = 0, false, l.buf[:0]
			continue
		}
		if len(l.buf) > 0 {
			l.line = append(l.buf, chunk[:len(chunk)-1]...)
		} else {
			l.line = chunk[:len(chunk)-1]
		}
		return true
	}
}

var (
	claudeReminder = regexp.MustCompile(`(?s)<system-reminder>(.*?)</system-reminder>`)
	// Claude Code's own metadata elements, removed one by one so text around them survives.
	claudeMeta = regexp.MustCompile(`(?s)<(command-name|command-message|local-command-stdout|local-command-stderr|local-command-caveat)>.*?</(command-name|command-message|local-command-stdout|local-command-stderr|local-command-caveat)>`)
	// A whole row of one or more background-task notices, each with its task id and status.
	claudeTaskNotice = regexp.MustCompile(`(?s)^\s*(?:<task-notification>\s*<task-id>[^<\n]+</task-id>.*?<status>[^<\n]+</status>.*?</task-notification>\s*)+$`)
	claudeArgs       = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	claudeMidTurn    = regexp.MustCompile(`(?s)^\s*The user sent a new message while you were working:\n(.*?)\n\nThis is how Claude Code surfaces messages the user sends mid-turn\b.*$`)
)

// claudeUserText removes what Claude Code adds to a user turn for the model, so a phone shows only
// what the person typed. A message sent mid-turn arrives inside a system reminder; its own text is
// kept and the explanation around it dropped. Other reminders and command metadata go entirely.
func claudeUserText(s string) string {
	s = claudeReminder.ReplaceAllStringFunc(s, func(block string) string {
		inner := claudeReminder.FindStringSubmatch(block)[1]
		if m := claudeMidTurn.FindStringSubmatch(inner); m != nil {
			return m[1]
		}
		return ""
	})
	if m := claudeMidTurn.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	s = claudeMeta.ReplaceAllString(s, "")
	s = claudeArgs.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}
