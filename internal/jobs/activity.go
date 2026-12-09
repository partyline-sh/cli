package jobs

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"partyline.sh/partyline/internal/tokenuse"
)

// Activity is a bounded, plain-text description of an engine event, never its output.
type Activity struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}

// TokenUsage is what a run's engine reported, the four classes apart. Input is input at the full
// rate. A summary written before the classes were recorded holds all of a codex run's input there,
// cached included, and no model.
type TokenUsage struct {
	Input      int64  `json:"input_tokens"`
	Output     int64  `json:"output_tokens"`
	CacheRead  int64  `json:"cache_read_tokens,omitempty"`
	CacheWrite int64  `json:"cache_write_tokens,omitempty"`
	Model      string `json:"model,omitempty"` // the model the run reported; "" when its output names none
	// Whole marks a report that covers the whole run (claude's final result): it replaces what
	// was counted, so a result read twice counts once. Codex reports each turn, which adds.
	Whole bool `json:"-"`
}

// AllInput is every input token, whatever it was charged as.
func (t TokenUsage) AllInput() int64 { return t.Input + t.CacheRead + t.CacheWrite }

// tokenUsage is an engine's usage object as a job records it, through the conversion loops and
// `ptln usage` share.
func tokenUsage(u tokenuse.Usage) *TokenUsage {
	c := u.Classes(u.CacheCreate)
	return &TokenUsage{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite}
}

// resultModel is the model of a claude result: the one in its modelUsage with the most output (a
// run's helpers may use others; the result's usage covers them all and is recorded under this one).
func resultModel(models map[string]struct {
	Output int64 `json:"outputTokens"`
}) string {
	best := ""
	for name, m := range models {
		if best == "" || m.Output > models[best].Output || (m.Output == models[best].Output && name < best) {
			best = name
		}
	}
	return best
}

type ActivitySummary struct {
	Searches     int64       `json:"searches"`
	PagesOpened  int64       `json:"pages_opened"`
	Commands     int64       `json:"commands"`
	Messages     int64       `json:"messages"`
	Tokens       *TokenUsage `json:"tokens,omitempty"`
	LastActivity time.Time   `json:"last_activity,omitzero"`
}

// Observe counts all entries, independently of retention.
func (s *ActivitySummary) Observe(entries []Activity, usage *TokenUsage) {
	for _, e := range entries {
		switch e.Kind {
		case "search":
			s.Searches++
		case "open":
			s.PagesOpened++
		case "command":
			s.Commands++
		case "message":
			s.Messages++
		}
		if e.At.After(s.LastActivity) {
			s.LastActivity = e.At
		}
	}
	if usage != nil {
		if s.Tokens == nil || usage.Whole {
			s.Tokens = &TokenUsage{}
		}
		s.Tokens.Input += usage.Input
		s.Tokens.Output += usage.Output
		s.Tokens.CacheRead += usage.CacheRead
		s.Tokens.CacheWrite += usage.CacheWrite
		if usage.Model != "" {
			s.Tokens.Model = usage.Model
		}
	}
}

var activityAssignment = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*=(?:"[^"\n]*"|'[^'\n]*'|[^\s;]+)`)

// activityShortSecret is the length below which a secret is matched only as a whole
// word: a three-letter value must not cut into ordinary words.
const activityShortSecret = 8

func activityWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// activitySecretIndex finds the next match of secret at or after offset. Secrets
// shorter than activityShortSecret characters match only between word boundaries.
func activitySecretIndex(s, secret string, offset int) int {
	whole := utf8.RuneCountInString(secret) < activityShortSecret
	for offset <= len(s) {
		i := strings.Index(s[offset:], secret)
		if i < 0 {
			return -1
		}
		i += offset
		if !whole {
			return i
		}
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		after, _ := utf8.DecodeRuneInString(s[i+len(secret):])
		if (i == 0 || !activityWordRune(before)) && (i+len(secret) == len(s) || !activityWordRune(after)) {
			return i
		}
		offset = i + 1
	}
	return -1
}

func activityRedact(s, secret string) string {
	var b strings.Builder
	last := 0
	for i := activitySecretIndex(s, secret, 0); i >= 0; i = activitySecretIndex(s, secret, last) {
		b.WriteString(s[last:i])
		b.WriteString("[redacted]")
		last = i + len(secret)
	}
	return b.String() + s[last:]
}

func activityText(s string, limit int, secrets []string) string {
	clean := func(s string) string {
		s = ansi.Strip(s)
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
				return -1
			}
			return r
		}, s)
	}
	s = clean(s)
	// Cut the original text before replacements can shorten it and pull later
	// command arguments into the preview. A secret crossing the cut is redacted too.
	cut, count := len(s), 0
	for i := range s {
		if count == limit {
			cut = i
			break
		}
		count++
	}
	boundary := false
	for _, secret := range secrets {
		secret = clean(secret)
		if secret == "" {
			continue
		}
		for offset := 0; offset < cut; {
			index := activitySecretIndex(s, secret, offset)
			if index < 0 {
				break
			}
			if index < cut && index+len(secret) > cut {
				cut, boundary = index, true
				break
			}
			offset = index + len(secret)
		}
	}
	s = s[:cut]
	if boundary {
		s += "[redacted]"
	}
	for _, secret := range secrets {
		if secret = clean(secret); secret != "" {
			s = activityRedact(s, secret)
		}
	}
	s = activityAssignment.ReplaceAllString(s, "[redacted assignment]")
	r := []rune(s)
	if len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

// ParseActivity accepts only the listed engine event fields. Malformed and unknown events
// produce nothing. at is the supervisor's receipt time; secrets are explicit inputs, not environment reads.
// The usage it returns is codex's for one turn or claude's for the whole run (TokenUsage.Whole).
func ParseActivity(engine string, line []byte, at time.Time, secrets ...string) ([]Activity, *TokenUsage) {
	var event struct {
		Type       string          `json:"type"`
		Usage      *tokenuse.Usage `json:"usage"`
		ModelUsage map[string]struct {
			Output int64 `json:"outputTokens"`
		} `json:"modelUsage"`
		Item struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Query   string `json:"query"`
			Text    string `json:"text"`
			Action  struct {
				Type    string   `json:"type"`
				Query   string   `json:"query"`
				Queries []string `json:"queries"`
				URL     string   `json:"url"`
				Pattern string   `json:"pattern"`
			} `json:"action"`
		} `json:"item"`
		Message struct {
			Content []struct {
				Type  string `json:"type"`
				Name  string `json:"name"`
				Text  string `json:"text"`
				Input struct {
					Query   string `json:"query"`
					URL     string `json:"url"`
					Command string `json:"command"`
				} `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &event) != nil {
		return nil, nil
	}
	var entries []Activity
	add := func(kind, text string) {
		limit := 120
		if kind == "command" {
			limit = 80
		}
		if kind == "message" {
			if end := strings.IndexAny(text, "\r\n"); end >= 0 {
				text = text[:end]
			}
		}
		if kind == "open" {
			u, err := url.Parse(text)
			if err != nil || u.Host == "" {
				return
			}
			text = u.Host + u.EscapedPath()
		}
		entries = append(entries, Activity{At: at, Kind: kind, Text: activityText(text, limit, secrets)})
	}
	if engine == "codex" {
		switch event.Type {
		case "turn.started":
			add("turn", "started")
		case "turn.completed":
			add("turn", "completed")
			if event.Usage == nil {
				return entries, nil
			}
			return entries, tokenUsage(*event.Usage)
		case "item.started", "item.completed":
			// Commands and searches appear both at start and completion; count each operation once.
			switch event.Item.Type {
			case "command_execution":
				if event.Type == "item.started" {
					add("command", event.Item.Command)
				}
			case "web_search":
				if event.Type == "item.completed" {
					a := event.Item.Action
					switch a.Type {
					case "search":
						query := a.Query
						if query == "" {
							query = strings.Join(a.Queries, "; ")
						}
						if query == "" {
							query = event.Item.Query
						}
						add("search", query)
					case "open_page":
						add("open", a.URL)
					case "find_in_page":
						add("find", a.Pattern)
					}
				}
			case "agent_message":
				if event.Type == "item.completed" {
					add("message", event.Item.Text)
				}
			}
		}
	} else if engine == "claude" && event.Type == "result" && event.Usage != nil {
		// The final result carries the run's whole usage; each assistant message's own usage is
		// part of it and is not counted.
		usage := tokenUsage(*event.Usage)
		usage.Model, usage.Whole = resultModel(event.ModelUsage), true
		return nil, usage
	} else if engine == "claude" && event.Type == "assistant" {
		for _, block := range event.Message.Content {
			switch block.Type {
			case "text":
				add("message", block.Text)
			case "tool_use":
				switch block.Name {
				case "WebSearch":
					add("search", block.Input.Query)
				case "WebFetch":
					add("open", block.Input.URL)
				case "Bash":
					add("command", block.Input.Command)
				}
			}
		}
	}
	return entries, nil
}
