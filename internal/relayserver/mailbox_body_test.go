package relayserver

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type mailboxReadError struct{ reads int }

func (b *mailboxReadError) Read([]byte) (int, error) {
	b.reads++
	return 0, errors.New("injected read failure")
}
func (*mailboxReadError) Close() error { return nil }

func TestMailboxBodyErrorsAndLimits(t *testing.T) {
	s := mailboxFixture(t)
	for _, c := range []struct {
		name   string
		body   io.Reader
		length int64
		want   int
	}{
		{"read failure", &mailboxReadError{}, -1, 400},
		{"known oversize", strings.NewReader(""), 524289, 413},
		{"stream oversize", strings.NewReader(strings.Repeat("x", 524289)), -1, 413},
		{"body boundary", strings.NewReader(strings.Repeat(" ", 524286) + "{}"), -1, 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", c.body)
			r.ContentLength = c.length
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != c.want {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func TestMailboxRateLimitBeforeBodyRead(t *testing.T) {
	s := mailboxFixture(t)
	for i := 0; i < 120; i++ {
		r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", strings.NewReader("{}"))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(i, w.Code)
		}
	}
	for _, path := range []string{"put", "list", "ack", "token"} {
		body := &mailboxReadError{}
		r := httptest.NewRequest("POST", "https://relay.test/mailbox/"+path, body)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 429 || body.reads != 0 {
			t.Fatal(path, w.Code, body.reads)
		}
	}
}
