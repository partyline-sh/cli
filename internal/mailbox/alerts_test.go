package mailbox

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

func TestPushReplayDayLimits(t *testing.T) {
	// 10,000 durable commits take over 10 minutes on a slow CI disk; this test checks the limits, not durability.
	outboxSync = "OFF"
	t.Cleanup(func() { outboxSync = "FULL" })
	o := NewOutbox(t.TempDir())
	defer o.Close()
	if err := o.open(); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	machine := key(t, bytes.Repeat([]byte{1}, 32))
	phone := key(t, bytes.Repeat([]byte{2}, 32))
	var messages []Message
	for i := 0; i < 10000; i++ {
		m := outboxMessage(fmt.Sprint(i))
		m.Conversation = fmt.Sprintf("session-%d", i%40)
		m.At = start.Add(time.Duration(i) * 24 * time.Hour / 10000).Format(time.RFC3339Nano)
		m.Alert = true
		messages = append(messages, m)
	}
	must(t, o.Queue(messages, []Recipient{{Route: "phone", Mailbox: true, Enabled: true}}, nil))
	var sent []time.Time
	last := map[string]time.Time{}
	for i := 0; i < 10000; i++ {
		now := start.Add(time.Duration(i) * 24 * time.Hour / 10000)
		conversation := fmt.Sprintf("session-%d", i%40)
		envelope, err := o.Next("mac", "phone", machine, phone.Public)
		must(t, err)
		if envelope.Sequence != uint64(i+1) {
			t.Fatal("replay skipped a message")
		}
		must(t, o.Accept("phone", envelope.Sequence))
		ok, err := o.ClaimAlert("phone", now, func(c string) bool { return c != "session-0" })
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			// A retained alert can belong to an earlier accepted conversation.
			must(t, o.db.QueryRow("SELECT conversation FROM alert_recent WHERE phone=? AND at=?", "phone", now.UnixNano()).Scan(&conversation))
			if conversation == "session-0" {
				t.Fatal("muted conversation alerted")
			}
			if previous := last[conversation]; !previous.IsZero() && now.Sub(previous) < time.Minute {
				t.Fatal("conversation limit")
			}
			count := 0
			for _, at := range sent {
				if at.After(now.Add(-time.Hour)) {
					count++
				}
			}
			if count >= 60 {
				t.Fatal("rolling hourly limit", count)
			}
			last[conversation] = now
			sent = append(sent, now)
		}
		if i == 5000 {
			if err := o.Close(); err != nil {
				t.Fatal(err)
			}
			if err := o.open(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("10,000 messages / 40 sessions / 24 hours: %d alert attempts", len(sent))
	if len(sent) == 0 || len(sent) > 1440 {
		t.Fatal(len(sent))
	}
	n, err := o.AlertCount("phone", start)
	if err != nil || n != len(sent) {
		t.Fatal(n, err)
	}
	n, err = o.AlertCount("phone", start.Add(24*time.Hour))
	if err != nil || n != 0 {
		t.Fatal(n, err)
	}
	// A clock moving backwards fails closed against the persisted future history.
	if _, err = o.db.Exec("INSERT INTO alert_pending VALUES('phone','backwards')"); err != nil {
		t.Fatal(err)
	}
	ok, err := o.ClaimAlert("phone", start, func(string) bool { return true })
	if err != nil || ok {
		t.Fatal("clock rollback", ok, err)
	}
}

func TestPushRollingBoundariesAndPhoneIsolation(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	if err := o.open(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	claim := func(phone, conversation string, at time.Time, want bool) {
		t.Helper()
		if _, err := o.db.Exec("INSERT OR IGNORE INTO alert_pending VALUES(?,?)", phone, conversation); err != nil {
			t.Fatal(err)
		}
		got, err := o.ClaimAlert(phone, at, func(string) bool { return true })
		if err != nil || got != want {
			t.Fatalf("%s %s: %v %v", phone, conversation, got, err)
		}
	}
	claim("a", "chat", now, true)
	claim("a", "chat", now.Add(time.Minute-time.Nanosecond), false)
	claim("a", "chat", now.Add(time.Minute), true)
	claim("b", "chat", now, true)
	for i := 0; i < 58; i++ {
		claim("a", fmt.Sprint(i), now.Add(time.Minute), true)
	}
	claim("a", "limit", now.Add(59*time.Minute), false)
	claim("a", "limit", now.Add(time.Hour), true)
	if err := o.RemovePhone("a"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"alert_pending", "alert_candidates", "alert_recent", "alert_days", "push_status"} {
		var n int
		if err := o.db.QueryRow("SELECT COUNT(*) FROM " + table + " WHERE phone='a'").Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
}

func TestPushRetainsTrailingAlert(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	must(t, o.open())
	now := time.Now()
	pending := func() {
		t.Helper()
		_, err := o.db.Exec("INSERT OR IGNORE INTO alert_pending VALUES('a','chat')")
		must(t, err)
	}
	claim := func(at time.Time, want bool) {
		t.Helper()
		got, err := o.ClaimAlert("a", at, func(string) bool { return true })
		must(t, err)
		if got != want {
			t.Fatalf("claim at %s: %v, want %v", at, got, want)
		}
	}
	pending()
	claim(now, true)
	pending()
	claim(now.Add(30*time.Second), false)
	pending() // another event coalesces into the same pending conversation
	must(t, o.Close())
	claim(now.Add(time.Minute), true)
	claim(now.Add(2*time.Minute), false)
	n, err := o.AlertCount("a", now)
	must(t, err)
	if n != 2 {
		t.Fatal(n)
	}
}

func TestPushRetainsAlertAtHourlyCap(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	must(t, o.open())
	now := time.Now()
	for i := 0; i < 60; i++ {
		_, err := o.db.Exec("INSERT INTO alert_recent VALUES('a',?,?)", fmt.Sprint(i), now.UnixNano())
		must(t, err)
	}
	_, err := o.db.Exec("INSERT INTO alert_pending VALUES('a','trailing')")
	must(t, err)
	ok, err := o.ClaimAlert("a", now.Add(30*time.Minute), func(string) bool { return true })
	must(t, err)
	if ok {
		t.Fatal("hourly cap exceeded")
	}
	must(t, o.Close())
	ok, err = o.ClaimAlert("a", now.Add(time.Hour), func(string) bool { return true })
	must(t, err)
	if !ok {
		t.Fatal("trailing alert lost at hourly cap")
	}
	ok, err = o.ClaimAlert("a", now.Add(2*time.Hour), func(string) bool { return true })
	must(t, err)
	if ok {
		t.Fatal("trailing alert repeated")
	}
}
