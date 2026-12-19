package relayserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestOneClientCannotFillUnauthenticatedSlots(t *testing.T) {
	_, host := fixture(t)
	for _, test := range []struct {
		path string
		cap  int
	}{{"/connect", 8}, {"/join-connect", 2}} {
		t.Run(test.path, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			dial := func(ip string) (*websocket.Conn, *http.Response, error) {
				return websocket.Dial(ctx, strings.Replace(host.URL, "http", "ws", 1)+test.path,
					&websocket.DialOptions{HTTPHeader: http.Header{"X-Forwarded-For": []string{ip}}})
			}
			for i := 0; i < test.cap; i++ {
				c, _, err := dial("198.51.100.1")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { c.CloseNow() })
				if test.path == "/connect" {
					waitForRelayAdmission(t, ctx, c)
				}
			}
			if c, response, err := dial("198.51.100.1"); err == nil {
				c.CloseNow()
				t.Fatal("one client consumed more than its pre-authentication allowance")
			} else if response == nil || response.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("wanted HTTP 429, response=%v error=%v", response, err)
			}
			c, _, err := dial("198.51.100.2")
			if err != nil {
				t.Fatalf("another client lost admission: %v", err)
			}
			c.CloseNow()
		})
	}
}

// The upgrade response can reach Dial before connect registers the peer. A pong
// proves the socket reached the read loop and consumes an unauthenticated slot.
func waitForRelayAdmission(t *testing.T, ctx context.Context, c *websocket.Conn) {
	t.Helper()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	kind, data, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageText || string(data) != "pong" {
		t.Fatalf("waiting for relay admission: kind=%v data=%q error=%v", kind, data, err)
	}
}

func TestDeviceInviteAllowanceIsPerMachine(t *testing.T) {
	s, host := fixture(t)
	member, memberToken := strings.Repeat("ab", 16), strings.Repeat("cd", 32)
	if _, err := s.db.Exec("INSERT INTO machines(id,hash) VALUES(?,?)", member, Digest(memberToken)); err != nil {
		t.Fatal(err)
	}
	issue := func(machine, token string, index, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"id": machine, "token": token,
			"hash": fmt.Sprintf("%064x", index), "route": fmt.Sprintf("%032x", index)})
		response, err := http.Post(host.URL+"/device-invite", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("invite %d: HTTP %d, want %d", index, response.StatusCode, want)
		}
	}
	for i := 1; i <= 16; i++ {
		issue(member, memberToken, i, http.StatusOK)
	}
	issue(member, memberToken, 17, http.StatusTooManyRequests)
	issue(fixtureID, fixtureToken, 18, http.StatusOK)
	if _, err := s.db.Exec("UPDATE device_invites SET expires=0 WHERE machine=?", member); err != nil {
		t.Fatal(err)
	}
	issue(member, memberToken, 19, http.StatusOK)
}

// stalledUpgrade holds a /connect handshake inside websocket.Accept, after
// admission and before the peer is registered.
type stalledUpgrade struct {
	header           http.Header
	entered, release chan struct{}
}

func (w *stalledUpgrade) Header() http.Header       { return w.header }
func (w *stalledUpgrade) Write([]byte) (int, error) { return 0, nil }
func (w *stalledUpgrade) WriteHeader(int)           {}
func (w *stalledUpgrade) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.entered <- struct{}{}
	<-w.release
	return nil, nil, errors.New("upgrade abandoned")
}

func TestUpgradingConnectionsHoldUnauthenticatedSlots(t *testing.T) {
	s, _ := fixture(t)
	request := func(client string) *http.Request {
		r := httptest.NewRequest("GET", "https://relay.test/connect", nil)
		r.RemoteAddr = "127.0.0.1:3000"
		r.Header = http.Header{"X-Forwarded-For": {client}, "Connection": {"Upgrade"}, "Upgrade": {"websocket"},
			"Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"AAAAAAAAAAAAAAAAAAAAAA=="}}
		return r
	}
	refused := func(client string) int {
		w := httptest.NewRecorder()
		s.connect(w, request(client))
		return w.Code
	}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stall := func(client string) {
		go func() {
			s.connect(&stalledUpgrade{http.Header{}, entered, release}, request(client))
			done <- struct{}{}
		}()
		<-entered
	}
	for i := 0; i < 8; i++ {
		stall("198.51.100.1")
	}
	if code := refused("198.51.100.1"); code != http.StatusTooManyRequests {
		t.Fatalf("ninth handshake from one client: HTTP %d, want 429", code)
	}
	for i := 8; i < 32; i++ {
		stall(fmt.Sprintf("198.51.100.%d", i/8+1))
	}
	if code := refused("198.51.100.9"); code != http.StatusServiceUnavailable {
		t.Fatalf("handshake beyond the unauthenticated cap: HTTP %d, want 503", code)
	}
	close(release)
	for i := 0; i < 32; i++ {
		<-done
	}
	s.mu.Lock()
	held, status := len(s.upgrading), s.admissionLocked("198.51.100.1")
	s.mu.Unlock()
	if held != 0 || status != 0 {
		t.Fatalf("abandoned upgrades kept their slots: held=%d status=%d", held, status)
	}
}
