package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestJobsBriefingIndividualMessages(t *testing.T) {
	var content strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&content, "### finding-%02d\nScore: %d/100\nA useful finding.\n\n", i, 100-i)
	}
	r, run, messages := notifyFixture(t, content.String())
	jobsTestOK(t, r.deliverNotification(context.Background(), run.ID, false))
	if len(*messages) != 20 {
		t.Fatalf("got %d messages, want one per finding", len(*messages))
	}
	for i, message := range *messages {
		if strings.Count(message, "finding-") != 1 || !strings.Contains(message, fmt.Sprintf("finding-%02d", i+1)) || utf8.RuneCountInString(message) >= 3500 {
			t.Fatalf("finding mixed, lost, reordered or oversized: %q", message)
		}
	}
}
func TestJobsBriefingFencesAndReviewBoundaries(t *testing.T) {
	content := "Intro\n### first-item\nExample:\n```md\n### not-an-item\n## not-a-review\n```\n### second-item\nSecond.\n## Source review\nReview.\n"
	items := jobsBriefingItems(content)
	if len(items) != 3 || !strings.HasPrefix(items[0], "Intro\n### first-item") || !strings.HasPrefix(items[1], "### second-item") || !strings.HasPrefix(items[2], "## Source review") || strings.Join(items, "") != content {
		t.Fatalf("incorrect item boundaries: %#v", items)
	}
}

func TestJobsBriefingPacingCancellationKeepsUnattemptedPartsPending(t *testing.T) {
	r, run, messages := notifyFixture(t, "### first-item\nOne.\n### second-item\nTwo.\n### third-item\nThree.\n")
	waits := 0
	r.notifyWait = func(context.Context) error { waits++; return context.Canceled }
	got := notifyDeliver(t, r, run)
	if waits != 1 || len(*messages) != 1 || got.Notify.Status != "partial" || got.Notify.Parts[0].Status != "sent" || got.Notify.Parts[1].Status != "pending" {
		t.Fatalf("incorrect paced cancellation: waits=%d messages=%d delivery=%+v", waits, len(*messages), got.Notify)
	}
}
