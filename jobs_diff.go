package main

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// jobsCommonLines finds an LCS in linear working space (Hirschberg), so a
// repository with many jobs does not require a quadratic allocation for review.
func jobsCommonLines(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	// Most form edits leave a long prefix and suffix unchanged. Remove those
	// before the quadratic-time LCS work, while retaining them as context.
	prefix := 0
	for prefix < min(len(a), len(b)) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < min(len(a), len(b))-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	if prefix+suffix > 0 {
		common := append([]string(nil), a[:prefix]...)
		common = append(common, jobsCommonLines(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix])...)
		return append(common, a[len(a)-suffix:]...)
	}
	if len(a) == 1 {
		for _, line := range b {
			if a[0] == line {
				return []string{a[0]}
			}
		}
		return nil
	}
	mid := len(a) / 2
	split := func() int {
		lengths := func(a, b []string, reverse bool) []int {
			row := make([]int, len(b)+1)
			for i := range a {
				prev := 0
				for j := range b {
					x, y := i, j
					if reverse {
						x, y = len(a)-1-i, len(b)-1-j
					}
					old := row[j+1]
					if a[x] == b[y] {
						row[j+1] = prev + 1
					} else {
						row[j+1] = max(row[j], row[j+1])
					}
					prev = old
				}
			}
			return row
		}
		left, right := lengths(a[:mid], b, false), lengths(a[mid:], b, true)
		best, at := -1, 0
		for j := range left {
			if n := left[j] + right[len(b)-j]; n > best {
				best, at = n, j
			}
		}
		return at
	}()
	return append(jobsCommonLines(a[:mid], b[:split]), jobsCommonLines(a[mid:], b[split:])...)
}

func jobsYAMLDiff(before, after []byte) string {
	if string(before) == string(after) {
		return ""
	}
	lines := func(b []byte) []string {
		if len(b) == 0 {
			return nil
		}
		// Keep line endings in the comparison, including a missing final newline.
		s := strings.SplitAfter(string(b), "\n")
		if s[len(s)-1] == "" {
			s = s[:len(s)-1]
		}
		return s
	}
	a, b := lines(before), lines(after)
	type edit struct {
		kind byte
		line string
	}
	var edits []edit
	i, j := 0, 0
	for _, common := range jobsCommonLines(a, b) {
		for i < len(a) && a[i] != common {
			edits = append(edits, edit{'-', a[i]})
			i++
		}
		for j < len(b) && b[j] != common {
			edits = append(edits, edit{'+', b[j]})
			j++
		}
		edits = append(edits, edit{' ', common})
		i++
		j++
	}
	for _, line := range a[i:] {
		edits = append(edits, edit{'-', line})
	}
	for _, line := range b[j:] {
		edits = append(edits, edit{'+', line})
	}
	var out strings.Builder
	// Fingerprints keep stale-review detection sensitive to changes outside hunks.
	fmt.Fprintf(&out, "index %x..%x\n", sha256.Sum256(before), sha256.Sum256(after))
	out.WriteString("--- a/.partyline/jobs.yaml\n+++ b/.partyline/jobs.yaml\n")
	old, next := 1, 1
	for start := 0; start < len(edits); {
		changed := start
		for changed < len(edits) && edits[changed].kind == ' ' {
			changed++
		}
		if changed == len(edits) {
			break
		}
		lo := max(start, changed-3)
		for _, e := range edits[start:lo] {
			if e.kind != '+' {
				old++
			}
			if e.kind != '-' {
				next++
			}
		}
		hi, last := changed+1, changed
		for hi < len(edits) && hi <= last+7 {
			if edits[hi].kind != ' ' {
				last = hi
			}
			hi++
		}
		hi = min(len(edits), last+4)
		nold, nnext := 0, 0
		for _, e := range edits[lo:hi] {
			if e.kind != '+' {
				nold++
			}
			if e.kind != '-' {
				nnext++
			}
		}
		o, n := old, next
		if nold == 0 {
			o--
		}
		if nnext == 0 {
			n--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", o, nold, n, nnext)
		for _, e := range edits[lo:hi] {
			out.WriteByte(e.kind)
			out.WriteString(e.line)
			if !strings.HasSuffix(e.line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		old, next, start = old+nold, next+nnext, hi
	}
	return out.String()
}
