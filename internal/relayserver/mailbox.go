package relayserver

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"
)

type mailboxRequest struct {
	ID        string          `json:"id"`
	Phone     string          `json:"phone"`
	Token     string          `json:"token"`
	Digest    *string         `json:"digest"`
	After     json.RawMessage `json:"after"`
	Seq       json.RawMessage `json:"seq"`
	Envelopes json.RawMessage `json:"envelopes"`
}

func (s *Server) mailbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || (r.URL.Path != "/mailbox/put" && r.URL.Path != "/mailbox/list" && r.URL.Path != "/mailbox/ack" && r.URL.Path != "/mailbox/token") {
		http.Error(w, "not found", 404)
		return
	}
	// TLS may terminate at the configured trusted proxy. Forwarded scheme from
	// any other peer is ignored, just like forwarded client addresses.
	if !s.mailboxHTTPS(r) {
		refuse(w)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != s.origin {
		refuse(w)
		return
	}
	if !s.allowHTTP(r) {
		http.Error(w, "rate limited", 429)
		return
	}
	headers := 0
	for key, values := range r.Header {
		for _, value := range values {
			headers += len(key) + len(value) + 4
		}
	}
	// net/http removes Host and Content-Length from Header.
	headers += len("Host: \r\n") + len(r.Host)
	if r.ContentLength >= 0 {
		headers += len("Content-Length: \r\n") + len(jsonNumber(r.ContentLength))
	}
	if headers > 4096 {
		http.Error(w, "headers too large", 431)
		return
	}
	if r.ContentLength > 524288 {
		http.Error(w, "too large", 413)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 524288))
	if err != nil {
		var limit *http.MaxBytesError
		if !errors.As(err, &limit) {
			http.Error(w, "invalid body", 400)
			return
		}
		http.Error(w, "too large", 413)
		return
	}
	var b mailboxRequest
	if !utf8.Valid(raw) || json.Unmarshal(raw, &b) != nil || !idPattern.MatchString(b.ID) || !idPattern.MatchString(b.Phone) {
		refuse(w)
		return
	}
	status, result, err := s.runMailbox(r, b)
	if err != nil {
		http.Error(w, "unavailable", 500)
		return
	}
	if status != 200 {
		message := "refused"
		if status == 429 {
			message = "token limit"
		}
		if detail, ok := result.(string); ok {
			message = detail
		}
		http.Error(w, message, status)
		return
	}
	reply(w, result)
}

// The single SQLite connection orders mailbox transactions and revocations.
// Never hold the peer lock while waiting for storage or an HTTP client.
func (s *Server) runMailbox(r *http.Request, b mailboxRequest) (int, any, error) {
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		return 500, nil, err
	}
	defer tx.Rollback()
	status, result, err := s.mailboxRequest(tx, r, b)
	if err == nil {
		err = tx.Commit()
	}
	return status, result, err
}

func (s *Server) mailboxRequest(tx *sql.Tx, r *http.Request, b mailboxRequest) (int, any, error) {
	bucket := Digest(s.rateKey(r))
	var blocked int
	if err := tx.QueryRow("SELECT COUNT(*) FROM mailbox_failures WHERE id=? AND until>?", bucket, s.now().UnixMilli()).Scan(&blocked); err != nil {
		return 500, nil, err
	}
	if blocked != 0 {
		return 429, nil, nil
	}
	machine := r.URL.Path == "/mailbox/put" || r.URL.Path == "/mailbox/token"
	var valid int
	var err error
	if machine {
		err = tx.QueryRow("SELECT COUNT(*) FROM machines WHERE id=? AND hash=?", b.ID, Digest(b.Token)).Scan(&valid)
	} else {
		err = tx.QueryRow(`SELECT COUNT(*) FROM devices d LEFT JOIN mailbox m ON m.machine=d.machine AND m.phone=d.phone
  WHERE d.machine=? AND d.phone=? AND (d.hash=? OR m.digest=?)`, b.ID, b.Phone, Digest(b.Token), Digest(b.Token)).Scan(&valid)
	}
	if err != nil {
		return 500, nil, err
	}
	if valid == 0 || !secretPattern.MatchString(b.Token) {
		return s.mailboxFailure(tx, bucket)
	}
	var device int
	if err = tx.QueryRow("SELECT COUNT(*) FROM devices WHERE machine=? AND phone=?", b.ID, b.Phone).Scan(&device); err != nil {
		return 500, nil, err
	}
	if device == 0 {
		return 403, nil, nil
	}
	p, err := mailboxState(tx, b.ID, b.Phone)
	if err != nil {
		return 500, nil, err
	}
	switch r.URL.Path {
	case "/mailbox/token":
		if b.Digest == nil || (*b.Digest != "" && !secretPattern.MatchString(*b.Digest)) {
			return 403, nil, nil
		}
		var digest any
		if *b.Digest != "" {
			digest = *b.Digest
		}
		_, err = tx.Exec(`INSERT INTO mailbox(machine,phone,digest) VALUES(?,?,?) ON CONFLICT(machine,phone)
  DO UPDATE SET digest=excluded.digest WHERE mailbox.digest IS NOT excluded.digest`, b.ID, b.Phone, digest)
		return 200, map[string]bool{"ok": true}, err
	case "/mailbox/list":
		after := p.Ack
		if len(b.After) != 0 && string(b.After) != "null" {
			var ok bool
			after, ok = mailboxSequence(b.After)
			if !ok {
				return 403, nil, nil
			}
		}
		if after > p.High {
			return 403, nil, nil
		}
		rows, err := tx.Query("SELECT seq,data FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq>? ORDER BY seq LIMIT 10", b.ID, b.Phone, after)
		if err != nil {
			return 500, nil, err
		}
		envelopes := []mailboxEnvelope{}
		for rows.Next() {
			var e mailboxEnvelope
			if err = rows.Scan(&e.Seq, &e.Data); err != nil {
				rows.Close()
				return 500, nil, err
			}
			envelopes = append(envelopes, e)
		}
		err = rows.Err()
		rows.Close()
		tombstones := []map[string]int64{}
		start := max(p.Ack, after) + 1
		if p.Lost >= start {
			tombstones = append(tombstones, map[string]int64{"from": start, "to": p.Lost})
		}
		return 200, map[string]any{"envelopes": envelopes, "ack": p.Ack, "high": p.High, "tombstones": tombstones}, err
	case "/mailbox/ack":
		seq, ok := mailboxSequence(b.Seq)
		if !ok || seq > p.High {
			return 403, nil, nil
		}
		if seq > p.Ack {
			_, err = tx.Exec(`UPDATE mailbox SET ack=?,bytes=bytes-(SELECT COALESCE(SUM(size),0) FROM mailbox_envelopes
   WHERE machine=? AND phone=? AND seq<=?) WHERE machine=? AND phone=?`, seq, b.ID, b.Phone, seq, b.ID, b.Phone)
			if err == nil {
				_, err = tx.Exec("DELETE FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?", b.ID, b.Phone, seq)
			}
		}
		return 200, map[string]int64{"ack": max(p.Ack, seq)}, err
	default:
		return s.mailboxPut(tx, b, p)
	}
}
