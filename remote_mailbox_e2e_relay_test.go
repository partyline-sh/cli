package main

import (
	"bytes"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"partyline.sh/partyline/internal/relayserver"
)

// No listener: every request runs the real self-run relay handler with TLS metadata.
type e2eRelay struct {
	t      *testing.T
	config relayserver.Config
	server *relayserver.Server
	fault  string
	calls  int
	first  []byte
}

func (r *e2eRelay) restart() {
	r.t.Helper()
	if r.server != nil {
		e2eOK(r.t, r.server.Close())
	}
	var err error
	r.server, err = relayserver.Open(r.config)
	e2eOK(r.t, err)
}
func (r *e2eRelay) serve(path string, raw []byte) *http.Response {
	r.calls++
	req := httptest.NewRequest("POST", "https://relay.test"+path, bytes.NewReader(raw))
	req.TLS = &tls.ConnectionState{}
	// Distinct clients keep this delivery proof independent of HTTP flood limits.
	req.RemoteAddr = fmt.Sprintf("192.0.%d.%d:1234", r.calls/250, r.calls%250+1)
	w := httptest.NewRecorder()
	r.server.ServeHTTP(w, req)
	return w.Result()
}
func (r *e2eRelay) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(raw, []byte("private numbered reply")) {
		r.t.Fatal("message plaintext crossed HTTP boundary")
	}
	if req.URL.Path != "/mailbox/put" {
		return r.serve(req.URL.Path, raw), nil
	}
	switch r.fault {
	case "drop":
		r.first = append([]byte(nil), raw...)
		r.fault = "reorder"
		return nil, errors.New("request dropped")
	case "reorder":
		if !bytes.Equal(raw, r.first) {
			r.t.Fatal("retry changed ciphertext")
		}
		var b map[string]json.RawMessage
		e2eOK(r.t, json.Unmarshal(raw, &b))
		var rows []json.RawMessage
		e2eOK(r.t, json.Unmarshal(b["envelopes"], &rows))
		// Split an upload into two requests and deliver the later request first.
		// The relay must refuse the later range, then accept the earlier range;
		// the uploader still sees failure and retries its original whole batch.
		b["envelopes"], err = json.Marshal(rows[5:])
		e2eOK(r.t, err)
		changed, err := json.Marshal(b)
		e2eOK(r.t, err)
		resp := r.serve(req.URL.Path, changed)
		if resp.StatusCode != 409 {
			r.t.Fatal("reordered upload accepted", resp.StatusCode)
		}
		b["envelopes"], err = json.Marshal(rows[:5])
		e2eOK(r.t, err)
		earlier, err := json.Marshal(b)
		e2eOK(r.t, err)
		accepted := r.serve(req.URL.Path, earlier)
		accepted.Body.Close()
		if accepted.StatusCode != 200 {
			r.t.Fatal("earlier request refused", accepted.StatusCode)
		}
		r.fault = "repeat"
		return resp, nil
	case "repeat":
		if !bytes.Equal(raw, r.first) {
			r.t.Fatal("restart changed ciphertext")
		}
		for i := 0; i < 2; i++ {
			resp := r.serve(req.URL.Path, raw)
			resp.Body.Close()
			if resp.StatusCode != 200 {
				r.t.Fatal("duplicate upload refused", resp.StatusCode)
			}
		}
		r.fault = ""
		return nil, errors.New("accepted response lost")
	}
	return r.serve(req.URL.Path, raw), nil
}
func (r *e2eRelay) post(path string, body any, out any, want int) {
	r.t.Helper()
	raw, err := json.Marshal(body)
	e2eOK(r.t, err)
	resp := r.serve(path, raw)
	defer resp.Body.Close()
	if resp.StatusCode != want {
		r.t.Fatalf("%s: status %d, want %d", path, resp.StatusCode, want)
	}
	if out != nil {
		e2eOK(r.t, json.NewDecoder(resp.Body).Decode(out))
	}
}
func e2eOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Fill the actual 100 MB limit through public put requests. Padding is opaque
// ciphertext-shaped load, not a collected conversation. It will expire before
// phone decryption; no store limits or production clocks are reduced for this test.
func (r *e2eRelay) saturate(m e2eMachine) uint64 {
	r.t.Helper()
	next := uint64(14)
	padding := make([]byte, 32768)
	for next < 3070 {
		rows := []map[string]any{}
		for i := 0; i < 10 && next < 3070; i++ {
			rows = append(rows, map[string]any{"seq": next, "data": padding})
			next++
		}
		r.post("/mailbox/put", map[string]any{"id": m.c.MachineID, "phone": m.phone.ID, "token": m.token, "envelopes": rows}, nil, 200)
	}
	batch := m.list(r, 12)
	if len(batch.Tombstones) != 1 || batch.Tombstones[0].From != 13 || batch.Tombstones[0].To < 13 {
		r.t.Fatal("capacity did not leave a visible gap")
	}
	db, err := sql.Open("sqlite", r.config.Database)
	e2eOK(r.t, err)
	defer db.Close()
	var size int64
	e2eOK(r.t, db.QueryRow("SELECT bytes FROM mailbox WHERE machine=? AND phone=?", m.c.MachineID, m.phone.ID).Scan(&size))
	if size > 100_000_000 || size < 99_000_000 {
		r.t.Fatal("capacity accounting", size)
	}
	return next - 1
}
func (r *e2eRelay) expire() {
	r.t.Helper()
	db, err := sql.Open("sqlite", filepath.Clean(r.config.Database))
	e2eOK(r.t, err)
	// Age only relay retention timestamps; keep the real minute sweep and 30 days.
	_, err = db.Exec("UPDATE mailbox_envelopes SET at=?", time.Now().Add(-31*24*time.Hour).UnixMilli())
	e2eOK(r.t, err)
	e2eOK(r.t, db.Close())
}
