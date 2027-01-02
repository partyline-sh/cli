package main

import (
	"io"
	"strings"
	"testing"
	"time"
)

type mailboxRepeatReader struct{}

func (mailboxRepeatReader) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 'x'
	}
	return len(b), nil
}

func TestMailboxCollectHundredsOfMBLineUsesBoundedChunks(t *testing.T) {
	// Generate the source without allocating or writing its 300 MiB body.
	const size = 300 << 20
	r := io.MultiReader(strings.NewReader(`{"message":{"role":"assistant","content":"`), io.LimitReader(mailboxRepeatReader{}, size), strings.NewReader("\"}}\n{}\n"))
	var skip *mailboxLongLine
	var offset int64
	complete := 0
	for tick := 0; tick < 30; tick++ {
		counter := &mailboxReadCounter{r: io.LimitReader(r, mailboxCollectBudget)}
		lines := newMailboxLines(counter, offset, skip)
		for lines.next() {
			complete++
			if complete == 1 && (!lines.large || len(lines.line) > 64*1024 || lines.size < size) {
				t.Fatal("unbounded record")
			}
		}
		if counter.n > mailboxCollectBudget {
			t.Fatal("tick exceeded budget")
		}
		skip, offset = lines.skip, lines.end
		if skip != nil && len(skip.Prefix) > 64*1024 {
			t.Fatal("unbounded checkpoint")
		}
		if counter.n == 0 {
			break
		}
	}
	if complete != 2 || skip != nil {
		t.Fatal("oversized record blocked following row", complete)
	}
}

func TestMailboxCollectLostOversizedSuffixCreatesGap(t *testing.T) {
	s, o, now := collectFixture(t)
	first := collectRow("first", now.Format(time.RFC3339Nano), "first")
	collectWrite(t, s.Path, first+strings.Repeat("x", 21<<20), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	collectWrite(t, s.Path, collectRow("new", now.Format(time.RFC3339Nano), "new"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 3 || got[0].ID != "first" || got[1].Kind != "gap" || got[2].ID != "new" {
		t.Fatal("lost suffix was not reported")
	}
}

func TestMailboxCollectPrefixEscapesAndNonMessages(t *testing.T) {
	s, _, now := collectFixture(t)
	for _, tail := range []string{`\`, `\u12`, string([]byte{0xe2, 0x82})} {
		prefix := []byte(`{"message":{"role":"assistant","content":"reply` + tail)
		got, err := mailboxCollectMessages(s, mailboxCompletePrefix(prefix), 0, now)
		if err != nil || len(got) != 1 || got[0].Text != "reply" {
			t.Fatal("partial escape lost message", err)
		}
	}
	for _, prefix := range []string{
		`{"message":{"role":"user","content":[{"type":"tool_result","content":"tool output`,
		`{"isMeta":true,"message":{"role":"user","content":"injected`,
		`{"message":{"role":"system","content":"policy`,
	} {
		got, err := mailboxCollectMessages(s, mailboxCompletePrefix([]byte(prefix)), 0, now)
		if err != nil || len(got) != 0 {
			t.Fatal("oversized nonmessage queued", err)
		}
	}
}
