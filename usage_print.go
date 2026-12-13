package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// The report as text.

func usagePrint(w io.Writer, rep usageReport) {
	fmt.Fprintf(w, "Tokens by local day (UTC%s), %s to %s\n\n", rep.UTCOffset, rep.Since, rep.Until)
	width := len("Last 9999 days")
	for _, l := range append(rep.Rows, rep.TopModels...) {
		width = max(width, len(termSafe(l.Key)))
	}
	width = min(width, 60)
	row := func(label string, t usageTokens, unreported int) {
		note := ""
		if unreported > 0 {
			note = fmt.Sprintf("  %d %s: %s", unreported, plural(unreported, "run", "runs"), usageTokensNotReported)
		}
		fmt.Fprintf(w, "  %-*s  %9s  %11s  %10s  %9s%s\n", width, trunc(termSafe(label), width), usageCount(t.Input), usageCount(t.CacheWrite), usageCount(t.CacheRead), usageCount(t.Output), note)
	}
	fmt.Fprintf(w, "  %-*s  %9s  %11s  %10s  %9s\n", width, "", "input", "cache write", "cache read", "output")
	row("Today", rep.Today, 0)
	days := 1
	if a, err := time.Parse("2006-01-02", rep.Since); err == nil {
		if b, err := time.Parse("2006-01-02", rep.Until); err == nil {
			days = int(b.Sub(a).Hours()/24) + 1
		}
	}
	row(fmt.Sprintf("Last %d %s", days, plural(days, "day", "days")), rep.Total, rep.Unreported)
	row(fmt.Sprintf("The %d before", days), rep.Previous, 0)
	fmt.Fprintf(w, "\nBy %s\n", rep.By)
	for _, l := range rep.Rows {
		row(l.Key, l.Tokens, l.Unreported)
		if l.Folder != "" {
			fmt.Fprintf(w, "  %-*s  %s\n", width, "", termSafe(strings.TrimPrefix(l.Engine+" · "+shortHome(l.Folder), " · ")))
		}
	}
	if len(rep.Rows) == 0 {
		fmt.Fprintln(w, "  nothing in this range")
	}
	if len(rep.TopModels) > 0 {
		fmt.Fprintln(w, "\nTop models")
		for _, l := range rep.TopModels {
			row(l.Key, l.Tokens, l.Unreported)
		}
	}
	fmt.Fprintln(w, "\nEngines")
	for _, e := range rep.Engines {
		status := e.Status
		if e.Reason != "" {
			status += " (" + termSafe(e.Reason) + ")"
		}
		fmt.Fprintf(w, "  %-12s %s\n", e.Engine, status)
	}
	for _, x := range rep.Excluded {
		fmt.Fprintf(w, "\n%d history %s left out: %s.\n", x.Files, plural(x.Files, "file", "files"), termSafe(x.Reason))
	}
	ix := rep.Index
	if ix.State != "complete" {
		fmt.Fprintf(w, "\nstill indexing: %d of %d history files, %s of %s read so far. The figures above cover that much; run it again to continue.\n",
			ix.FilesIndexed, ix.Files, humanSize(ix.BytesIndexed), humanSize(ix.Bytes))
	}
	if n := len(ix.Unreadable); n > 0 {
		fmt.Fprintf(w, "\n%d history %s could not be read and %s not counted above. It is tried again on every run.\n", n, plural(n, "file", "files"), plural(n, "is", "are"))
		for _, u := range ix.Unreadable {
			fmt.Fprintf(w, "  %s: %s\n", termSafe(shortHome(u.File)), termSafe(u.Reason))
		}
	}
	if ix.SkippedLines > 0 {
		fmt.Fprintf(w, "\n%d history %s too long to read and left out.\n", ix.SkippedLines, plural(ix.SkippedLines, "line was", "lines were"))
	}
}

// usageTokensNotReported is said of a job run whose record holds no tokens: it is never shown as
// a run that used none.
const usageTokensNotReported = "tokens not reported"

// usageCount is humanTokens with a unit for billions, which a week of cache reads reaches.
func usageCount(n int64) string {
	if n >= 1_000_000_000 {
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	}
	return humanTokens(n)
}
