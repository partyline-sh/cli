package privatewords

import (
	"fmt"
	"strconv"
	"strings"
)

// AllowMarker on a line exempts that line, and only that line. It exists for the few places a
// listed word is load-bearing (a CI runner label, say); it is visible in the diff, so a reviewer
// sees every use of it.
const AllowMarker = "private-words:allow"

// Finding is one listed pattern on one line. It never carries the matched text.
type Finding struct {
	Path   string
	Line   int // 0 for a match in the path itself
	Source string
	Masked string
}

func (f Finding) String() string {
	where := f.Path
	if f.Line > 0 {
		where += ":" + strconv.Itoa(f.Line)
	} else {
		where += " (file name)"
	}
	return fmt.Sprintf("%s: private word %q (%s)", where, f.Masked, f.Source)
}

// Set is a compiled list.
type Set struct{ entries []Entry }

// NewSet builds a set from parsed entries.
func NewSet(es []Entry) *Set { return &Set{entries: es} }

// Len is the number of patterns.
func (s *Set) Len() int { return len(s.entries) }

// Line returns a finding for every listed pattern on one line.
func (s *Set) Line(path string, n int, line string) []Finding {
	if strings.Contains(line, AllowMarker) {
		return nil
	}
	var out []Finding
	for _, e := range s.entries {
		if m := e.find(line); m != "" {
			out = append(out, Finding{Path: path, Line: n, Source: e.Source, Masked: Mask(m)})
		}
	}
	return out
}

// Path checks a file name.
func (s *Set) Path(path string) []Finding { return s.Line(path, 0, path) }

// Text checks every line of a text. Binary content is checked too: a home path inside a stray
// build output is as public as one in a source file.
func (s *Set) Text(path, text string) []Finding {
	var out []Finding
	for i, line := range strings.Split(text, "\n") {
		out = append(out, s.Line(path, i+1, line)...)
	}
	return out
}

// Diff checks only the lines a unified diff ADDS, numbered in the new file. Unchanged and removed
// lines are not the change under review. The names of added files are checked with Path, from
// `git diff --name-only --diff-filter=CRA`: an empty new file has no hunk to read a name from. It
// expects `git -c core.quotePath=false diff -U0 --no-color --no-ext-diff` output.
func (s *Set) Diff(diff string) []Finding {
	var out []Finding
	path, n, header := "", 0, false
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			path, n, header = "", 0, true
			continue
		}
		if header {
			switch {
			case strings.HasPrefix(line, "+++ "):
				path = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			case strings.HasPrefix(line, "@@ "):
				header, n = false, hunkStart(line)
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "@@ "):
			n = hunkStart(line)
		case strings.HasPrefix(line, "+") && path != "":
			out = append(out, s.Line(path, n, line[1:])...)
			n++
		}
	}
	return out
}

// hunkStart reads c from "@@ -a,b +c,d @@".
func hunkStart(h string) int {
	f := strings.Fields(h)
	if len(f) < 3 {
		return 0
	}
	num, _, _ := strings.Cut(strings.TrimPrefix(f[2], "+"), ",")
	v, _ := strconv.Atoi(num)
	return v
}
