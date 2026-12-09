// Package privatewords keeps names that must never be committed — people, clients, machines,
// private projects, home paths, LAN addresses — out of a repository.
//
// The list itself is private data, so it never lives in a working tree: a user list in the
// partyline state directory applies to every repository, and an optional repository list sits in
// the git common directory (`<common>/info/private-words`), which git never commits and every
// worktree shares.
//
// A plain line is a word or phrase, matched case-insensitively and only as a whole word: the
// characters on either side must not be letters or digits, so `name` matches `name-x`, `name_x`
// and `/name/`, but not `names` or `rename`. A line starting `re:` is a Go regular expression,
// matched as written. Findings never carry the matched text, only a masked form of it.
package privatewords

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Entry is one pattern of a list.
type Entry struct {
	Text   string // the word or phrase, or the expression for a Regex entry
	Regex  bool
	Source string // why it is listed: the text after `# auto:`, another comment, or "listed"
	re     *regexp.Regexp
}

// Key is the form two entries are compared in: plain words case-insensitively.
func (e Entry) Key() string {
	if e.Regex {
		return "re:" + e.Text
	}
	return strings.ToLower(e.Text)
}

// ParseList reads a list. A line that cannot be compiled is an error rather than a skipped line: a
// pattern silently dropped is a word silently allowed.
func ParseList(data string) ([]Entry, error) {
	var out []Entry
	for i, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		source := "listed"
		if j := strings.Index(line, " #"); j >= 0 {
			c := strings.TrimSpace(line[j+2:])
			line = strings.TrimSpace(line[:j])
			if c != "" {
				source = strings.TrimSpace(strings.TrimPrefix(c, "auto:"))
			}
		}
		e := Entry{Text: line, Source: source}
		if rest, ok := strings.CutPrefix(line, "re:"); ok {
			e.Text, e.Regex = strings.TrimSpace(rest), true
		}
		if err := e.compile(); err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}

// boundary is "not a letter or digit": the edges of a whole word.
const boundary = `[^\p{L}\p{N}]`

func (e *Entry) compile() error {
	if e.Text == "" {
		return fmt.Errorf("empty pattern")
	}
	expr := e.Text
	if !e.Regex {
		expr = `(?i)(?:^|` + boundary + `)(` + regexp.QuoteMeta(e.Text) + `)(?:$|` + boundary + `)`
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return fmt.Errorf("bad pattern: %v", err)
	}
	e.re = re
	return nil
}

// find returns the matched text of the entry in s, or "" when it does not match.
func (e Entry) find(s string) string {
	m := e.re.FindStringSubmatch(s)
	switch {
	case m == nil:
		return ""
	case len(m) > 1 && !e.Regex:
		return m[1]
	case m[0] == "":
		return "?"
	}
	return m[0]
}

// LoadFiles reads every list that exists; a missing file is not an error. It returns the entries,
// deduplicated, and the paths that were read.
func LoadFiles(paths ...string) ([]Entry, []string, error) {
	var all []Entry
	var read []string
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, read, err
		}
		es, err := ParseList(string(b))
		if err != nil {
			return nil, read, fmt.Errorf("%s: %w", p, err)
		}
		read = append(read, p)
		for _, e := range es {
			if !seen[e.Key()] {
				seen[e.Key()] = true
				all = append(all, e)
			}
		}
	}
	return all, read, nil
}

// ReadKeys returns the lower-cased plain lines of a file (a list or an ignore file), ignoring
// comments. Missing file: empty set.
func ReadKeys(path string) map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if j := strings.Index(line, " #"); j >= 0 {
			line = strings.TrimSpace(line[:j])
		}
		if line != "" && !strings.HasPrefix(line, "#") {
			out[strings.ToLower(line)] = true
		}
	}
	return out
}

// Mask shows the first and last character and hides the rest: enough to recognise a word you
// listed, not enough to publish it in a log.
func Mask(s string) string {
	r := []rune(s)
	if len(r) <= 2 {
		return strings.Repeat("*", len(r))
	}
	return string(r[0]) + strings.Repeat("*", len(r)-2) + string(r[len(r)-1])
}
