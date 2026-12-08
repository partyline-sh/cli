package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

const mailboxCollectBudget = 16 * 1024 * 1024

type mailboxCollectPosition struct {
	Offset       int64
	Identity     string
	FileIdentity string
	Head         []byte
	Since        time.Time
	RewriteUntil int64
	Rewrite      bool
	Size         int64
	Modified     time.Time
	Settled      bool
	Skip         *mailboxLongLine
	Dir          string // the folder the conversation last recorded: the origin of its deliveries
}

type mailboxSource struct {
	Path, Engine, ID string
	DiscoveryFailed  bool
	Modified         time.Time
}

// mailboxOrigin is the origin of a delivery the collector writes itself (a gap notice).
func mailboxOrigin(s mailboxSource, dir string) string {
	if s.Engine == "chat" {
		return remoteOriginPerson
	}
	return dir
}

func mailboxDigest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// One source is consumed in physical order. Queue commits before the cursor, so
// any interruption replays the same message instead of skipping it.
func collectMailboxSource(o *mailbox.Outbox, s mailboxSource, phones []mailbox.Recipient, now time.Time, budget int64) (read int64, err error) {
	if s.DiscoveryFailed {
		return 0, fmt.Errorf("mailbox: session metadata unavailable")
	}
	raw, err := o.CollectState(s.Path)
	if err != nil {
		return 0, err
	}
	p := mailboxCollectPosition{Since: now.Add(-30 * 24 * time.Hour)}
	if len(raw) != 0 {
		if err = json.Unmarshal(raw, &p); err != nil {
			return 0, err
		}
	}
	info, err := os.Stat(s.Path)
	if err != nil {
		return 0, err
	}
	if p.Identity != "" && p.FileIdentity == mailboxFileIdentity(info) && info.Size() == p.Size && p.Offset == p.Size && info.ModTime().Equal(p.Modified) {
		return 0, nil
	}
	f, err := os.Open(s.Path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return 0, err
	}
	identity, head, settled := mailboxSourceIdentity(s.Path, info, f)
	if !settled && len(head) < 64*1024 {
		return 0, nil
	}
	probe := transcriptCursor{head: p.Head, settled: p.Settled}
	if p.Identity != "" && (p.Identity != identity || info.Size() < p.Size || info.Size() < p.Offset || probe.rewritten(f)) {
		if p.Settled && (p.Offset < p.Size || p.Skip != nil) {
			gap := mailbox.Message{V: 1, Conversation: s.ID, ID: "rewrite:" + p.Identity + ":" + fmt.Sprint(p.Offset) + ":" + identity + ":" + p.Modified.UTC().Format(time.RFC3339Nano), Rev: 1, At: p.Modified.UTC().Format(time.RFC3339Nano), Kind: "gap", Origin: mailboxOrigin(s, p.Dir), Text: "Conversation file replaced or truncated; unread messages may be missing."}
			if err = o.Queue([]mailbox.Message{gap}, phones, nil); err != nil {
				return 0, err
			}
		}
		p.RewriteUntil = p.Size
		p.Offset, p.Rewrite, p.Skip = 0, true, nil
	}
	p.Identity, p.Head = identity, head
	p.FileIdentity = mailboxFileIdentity(info)
	p.Settled = p.Settled || settled
	p.Size, p.Modified = info.Size(), info.ModTime()
	save := func(fp string) error { b, _ := json.Marshal(p); return o.CollectSave(s.Path, b, s.ID, fp) }
	// Persist source identity before Queue so a crash can detect a rewrite.
	if err = save(""); err != nil {
		return 0, err
	}
	if _, err = f.Seek(p.Offset, io.SeekStart); err != nil {
		return 0, err
	}
	// Charge physical reads, including skipped rows and incomplete records.
	counter := &mailboxReadCounter{r: io.LimitReader(f, budget)}
	defer func() { read = counter.n }()
	lines := newMailboxLines(counter, p.Offset, p.Skip)
	for lines.next() {
		line := lines.line
		if lines.large {
			line = mailboxCompletePrefix(line)
		}
		if mailboxTurnFinished(s.Engine, line) && pushAlertOn(alertTurn) {
			if err = o.FinishTurn(s.ID); err != nil {
				return 0, err
			}
		}
		if dir := mailboxLineDir(line); dir != "" && s.Engine != "chat" {
			p.Dir = dir
		}
		messages, e := mailboxCollectMessages(s, line, lines.start, now)
		if e != nil {
			return 0, e
		}
		if lines.large {
			for i := range messages {
				messages[i].Text = mailboxCut(messages[i].Text, 64*1024, lines.size)
			}
		}
		for _, m := range messages {
			if s.Engine != "chat" {
				m.Origin = p.Dir
			}
			// Decided as things are now, as it will be again when sealed: text from a data
			// boundary is passed over for good, and nothing of it is kept in the store.
			if ok, e := remoteOriginOutside(m.Origin); e != nil {
				return 0, e
			} else if !ok {
				continue
			}
			at, e := time.Parse(time.RFC3339Nano, m.At)
			if e != nil {
				m.At, e = o.CollectTime(m, now, p.Rewrite)
				if e != nil {
					return 0, e
				}
				at, _ = time.Parse(time.RFC3339Nano, m.At)
			}
			if at.Before(p.Since) {
				continue
			}
			fp := mailboxDigest([]byte(m.At + "\x00" + m.Kind + "\x00" + mailboxDigest([]byte(m.Text))))
			seen := false
			if p.Rewrite && mailboxNativeID(s, line) == "" {
				seen, e = o.CollectSeen(s.ID, fp)
				if e != nil {
					return 0, e
				}
			}
			if !seen {
				m.Rev, e = o.CollectRevision(m)
				if e != nil {
					return 0, e
				}
				if e = o.Queue([]mailbox.Message{m}, phones, nil); e != nil {
					return 0, e
				}
			}
			// Save fingerprint before advancing the source. Stable IDs absorb a replay.
			if e = save(fp); e != nil {
				return 0, e
			}
		}
		p.Offset, p.Skip = lines.end, nil
		p.Settled = true
		if p.Offset >= p.RewriteUntil || p.Offset == info.Size() {
			p.Rewrite = false
		}
		if err = save(""); err != nil {
			return 0, err
		}
	}
	if lines.skip != nil {
		p.Offset, p.Skip = lines.end, lines.skip
		if err = save(""); err != nil {
			return 0, err
		}
	}
	return 0, lines.err
}
