package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type limitAccount struct{ Engine, Home string }
type quotaWindow struct {
	Used  *float64 `json:"used_percentage"`
	Reset int64    `json:"resets_at"`
}
type quotaSnapshot struct {
	At         time.Time
	Week, Five *quotaWindow
}

func accountEnv(engine string) string {
	switch engine {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "codex":
		return "CODEX_HOME"
	}
	return ""
}
func configHome(engine string) string {
	if path := os.Getenv(accountEnv(engine)); filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "."+engine)
}

// accountHomeNeedsEnv reports whether a launch must be told its configuration folder. The default
// folder is left unset: Claude Code keeps its main config in ~/.claude.json only while
// CLAUDE_CONFIG_DIR is unset, and in <dir>/.claude.json once it is set, even to ~/.claude, so
// setting the default splits MCP servers, trust and history between Partyline sessions and a
// plain terminal. Any other folder (an attached account, or one the person set themselves) is
// passed through. The variable's current value is not consulted: a launch made from inside an
// older Partyline pane inherits the default from it, and passing that on would keep the split.
func accountHomeNeedsEnv(engine, home string) bool {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	return filepath.Clean(home) != filepath.Join(userHome, "."+engine)
}

func quotaCache(home string) string {
	return filepath.Join(stateDir(), "limits", fmt.Sprintf("claude-%x.json", sha256.Sum256([]byte(home))))
}

// The filter forwards the exact status-line input to an existing renderer.
// Only the two numeric windows and their observation time reach disk.
func collectClaudeQuota(in io.Reader, out io.Writer, home string) {
	var b bytes.Buffer
	n, _ := io.CopyN(io.MultiWriter(out, &b), in, 1<<20)
	if n == 1<<20 {
		_, _ = io.Copy(out, in)
		return
	}
	var payload struct {
		Limits *struct {
			Week *quotaWindow `json:"seven_day"`
			Five *quotaWindow `json:"five_hour"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(b.Bytes(), &payload) != nil || payload.Limits == nil {
		return
	}
	data, err := json.Marshal(quotaSnapshot{time.Now(), payload.Limits.Week, payload.Limits.Five})
	if err == nil {
		_ = writeJobsAtomic(quotaCache(home), data)
	}
}

// Run only the renderer configured in the user's own profile. Its command can
// contain private values and must not be copied into tmux or engine argv.
func renderClaudeStatus(home string) error {
	b, err := os.ReadFile(filepath.Join(home, "settings.json"))
	if err != nil {
		return err
	}
	var cfg struct {
		Line struct{ Type, Command string } `json:"statusLine"`
	}
	if err = json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg.Line.Type != "command" || cfg.Line.Command == "" {
		return nil
	}
	cmd := exec.Command("sh", "-c", cfg.Line.Command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// Attach at execution time, so saved pane specs never contain the user's status-line command.
func withClaudeQuota(sp Spec, argv []string) []string {
	if len(argv) == 0 || filepath.Base(argv[0]) != "claude" {
		return argv
	}
	home := sp.AccountHome
	if home == "" {
		home = configHome("claude")
	}
	dir := sp.Dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			file := filepath.Join(path, ".claude", name)
			if file == filepath.Join(home, "settings.json") {
				continue
			}
			b, err := os.ReadFile(file)
			if err == nil {
				var obj map[string]json.RawMessage
				if json.Unmarshal(b, &obj) != nil || obj["statusLine"] != nil {
					return argv
				}
			}
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	var settings struct {
		Line map[string]any `json:"statusLine"`
	}
	if b, err := os.ReadFile(filepath.Join(home, "settings.json")); err == nil {
		if json.Unmarshal(b, &settings) != nil {
			return argv
		}
	} else if !os.IsNotExist(err) {
		return argv
	}
	filter := shQuote(selfExe()) + " limits-statusline"
	line := settings.Line
	if line == nil {
		line = map[string]any{"type": "command", "command": filter + " >/dev/null"}
	} else {
		old, ok := line["command"].(string)
		if !ok || line["type"] != "command" || old == "" {
			return argv
		}
		line["command"] = filter + " | " + shQuote(selfExe()) + " limits-statusline render"
	}
	for i, arg := range argv {
		if strings.HasPrefix(arg, "--settings=") {
			return argv
		}
		if arg != "--settings" {
			continue
		}
		if i+1 >= len(argv) || !strings.Contains(argv[i+1], " memory-hook") {
			return argv
		}
		var cfg map[string]any
		if json.Unmarshal([]byte(argv[i+1]), &cfg) != nil || cfg == nil || cfg["statusLine"] != nil {
			return argv
		}
		cfg["statusLine"] = line
		data, _ := json.Marshal(cfg)
		result := append([]string(nil), argv...)
		result[i+1] = string(data)
		return result
	}
	data, _ := json.Marshal(map[string]any{"statusLine": line})
	return append(append([]string(nil), argv...), "--settings", string(data))
}

type codexQuotaWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int      `json:"window_minutes"`
	Reset   int64    `json:"resets_at"`
}

// The last quota read from each codex home, with the rollouts it was read from: the status bar and
// the watcher's state snapshot ask every few seconds, and rereading a rollout's last 2 MB each time
// cost more than everything else they do.
var (
	codexQuotaMu    sync.Mutex
	codexQuotaCache = map[string]codexQuotaEntry{}
)

type codexQuotaEntry struct {
	key  string
	snap quotaSnapshot
}

func readCodexQuota(home string) quotaSnapshot {
	files, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl"))
	type candidate struct {
		path string
		at   time.Time
	}
	list := make([]candidate, 0, len(files))
	var key strings.Builder // every rollout's size and mtime: the files are only ever appended to
	for _, f := range files {
		var at time.Time
		var size int64
		if fi, err := os.Stat(f); err == nil {
			at, size = fi.ModTime(), fi.Size()
		}
		list = append(list, candidate{f, at})
		fmt.Fprintf(&key, "%s\x00%d\x00%d\n", f, size, at.UnixNano())
	}
	codexQuotaMu.Lock()
	defer codexQuotaMu.Unlock()
	if c, ok := codexQuotaCache[home]; ok && c.key == key.String() {
		return c.snap
	}
	sort.Slice(list, func(i, j int) bool { return list[i].at.After(list[j].at) })
	var latest quotaSnapshot
	defer func() { codexQuotaCache[home] = codexQuotaEntry{key.String(), latest} }()
	for _, f := range list {
		if !latest.At.IsZero() && f.at.Before(latest.At) {
			break
		}
		fh, err := os.Open(f.path)
		if err != nil {
			continue
		}
		// Bound work per transcript and skip partial or oversized JSON records.
		info, err := fh.Stat()
		if err != nil {
			fh.Close()
			continue
		}
		start := max(int(info.Size())-(2<<20), 0)
		_, _ = fh.Seek(int64(start), 0)
		tail, _ := io.ReadAll(io.LimitReader(fh, 2<<20))
		fh.Close()
		if start > 0 {
			_, tail, _ = bytes.Cut(tail, []byte("\n"))
		}
		for _, line := range bytes.Split(tail, []byte("\n")) {
			if !bytes.Contains(line, []byte(`"rate_limits"`)) {
				continue
			}
			var e struct {
				Timestamp time.Time
				Type      string
				Payload   struct {
					Type   string
					Limits *struct {
						ID                 string `json:"limit_id"`
						Primary, Secondary *codexQuotaWindow
					} `json:"rate_limits"`
				}
			}
			if json.Unmarshal(line, &e) != nil || e.Type != "event_msg" || e.Payload.Type != "token_count" || !e.Timestamp.After(latest.At) {
				continue
			}
			limits := e.Payload.Limits
			if limits == nil || limits.ID != "" && limits.ID != "codex" {
				continue
			}
			snap := quotaSnapshot{At: e.Timestamp}
			for _, w := range []*codexQuotaWindow{limits.Primary, limits.Secondary} {
				if w == nil {
					continue
				}
				window := &quotaWindow{w.Used, w.Reset}
				switch w.Minutes {
				case 10080:
					snap.Week = window
				case 300:
					snap.Five = window
				}
			}
			latest = snap
		}
	}
	return latest
}
func bindLimitProfile(sp *Spec) {
	if len(sp.Argv) == 0 || sp.AccountHome != "" {
		return
	}
	if env := accountEnv(filepath.Base(sp.Argv[0])); env != "" {
		sp.AccountHome = configHome(filepath.Base(sp.Argv[0]))
	}
}

type accountReading struct {
	Label string
	Quota quotaSnapshot
}
type menuQuota []accountReading

func menuAccounts(items []tmuxMenuItem) []limitAccount {
	seen := map[limitAccount]bool{}
	var accounts []limitAccount
	for _, item := range items {
		if item.paneID == "" || accountEnv(item.engine) == "" {
			continue
		}
		home := item.accountHome
		if home == "" {
			home = configHome(item.engine)
		}
		a := limitAccount{item.engine, home}
		if !seen[a] {
			seen[a] = true
			accounts = append(accounts, a)
		}
	}
	return accounts
}
func readMenuQuota(accounts []limitAccount) menuQuota {
	var result menuQuota
	for _, a := range accounts {
		var q quotaSnapshot
		if a.Engine == "codex" {
			q = readCodexQuota(a.Home)
		} else if b, err := os.ReadFile(quotaCache(a.Home)); err == nil {
			_ = json.Unmarshal(b, &q)
		}
		label := map[string]string{"claude": "Claude", "codex": "Codex"}[a.Engine]
		userHome, _ := os.UserHomeDir()
		if a.Home != filepath.Join(userHome, "."+a.Engine) {
			label += " " + strings.Map(func(r rune) rune {
				if !unicode.IsPrint(r) {
					return -1
				}
				return r
			}, a.Home)
		}
		result = append(result, accountReading{label, q})
	}
	return result
}
func quotaRemaining(w *quotaWindow, now time.Time) (int, bool) {
	if w == nil || w.Used == nil || !(*w.Used >= 0 && *w.Used <= 100) || w.Reset > 0 && !time.Unix(w.Reset, 0).After(now) {
		return 0, false
	}
	return int(math.Round(100 - *w.Used)), true
}

// quotaLow is the percentage left at or under which a limit is drawn as a warning.
const quotaLow = 20

func quotaMeter(st gateStyle, left int) string {
	on := int(math.Round(float64(left) / 10))
	shade := st.th.Success
	if left <= quotaLow {
		shade = st.th.Warning
	}
	return st.fg(shade).Render(strings.Repeat("━", on)) + st.faint(strings.Repeat("━", 10-on)) + st.fg(shade).Render(fmt.Sprintf(" %3d%%", left))
}
