package main

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Incoming webhooks permit about one message per second. Pace before marking
// the next part as sending; cancellation does not leave an unattempted POST
// recorded as uncertain. HTTP errors retain the existing no-auto-retry rule.
func jobsWaitSlack(ctx context.Context) error {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Each finding starts a new message, even when several would fit in Slack's
// limit. A preamble belongs to the first finding; a level-two review section
// starts its own message. Fenced examples must not create fake findings.
func jobsBriefingItems(markdown string) []string {
	var items []string
	start, offset := 0, 0
	seenHeading := false
	fence := ""
	for _, line := range strings.SplitAfter(markdown, "\n") {
		text := strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimLeft(text, " ")
		if len(text)-len(trimmed) <= 3 {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				marker, n := trimmed[0], 0
				for n < len(trimmed) && trimmed[n] == marker {
					n++
				}
				if fence == "" {
					fence = trimmed[:n]
				} else if marker == fence[0] && n >= len(fence) && strings.TrimSpace(trimmed[n:]) == "" {
					fence = ""
				}
			} else if fence == "" && (strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "## ")) {
				if seenHeading {
					items = append(items, markdown[start:offset])
					start = offset
				}
				seenHeading = true
			}
		}
		offset += len(line)
	}
	items = append(items, markdown[start:])
	return items
}

// Convert before measuring: Slack link syntax and escaping can expand text.
// Oversized generic items retain continuations; the news validator separately
// requires every selected finding to fit a single message.
func jobsBriefingParts(markdown string) []string {
	items := jobsBriefingItems(markdown)
	if len(items) == 1 && utf8.RuneCountInString(jobsMrkdwn(markdown)) < 3500 {
		return []string{jobsMrkdwn(markdown)}
	}
	count := max(2, len(items))
	for {
		width := len(fmt.Sprintf("(%d/%d) ", count, count))
		var parts []string
		for _, item := range items {
			parts = append(parts, jobsSplitText(jobsMrkdwn(item), 3499-width)...)
		}
		if len(fmt.Sprintf("(%d/%d) ", len(parts), len(parts))) > width {
			count = len(parts)
			continue
		}
		for i := range parts {
			parts[i] = fmt.Sprintf("(%d/%d) %s", i+1, len(parts), parts[i])
		}
		return parts
	}
}
