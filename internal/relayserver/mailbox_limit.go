package relayserver

import (
	"database/sql"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

func jsonNumber(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Server) mailboxHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	for _, prefix := range s.trustedProxies {
		if prefix.Contains(ip.Unmap()) {
			return r.Header.Get("X-Forwarded-Proto") == "https"
		}
	}
	return false
}

// Partial failure budgets are bounded memory; only blocked addresses (hashed)
// are persisted, so a restart cannot bypass a reached limit.
func (s *Server) mailboxFailure(tx *sql.Tx, bucket string) (int, any, error) {
	s.mailboxFailureMu.Lock()
	defer s.mailboxFailureMu.Unlock()
	if s.mailboxFailures == nil {
		s.mailboxFailures = make(map[string]requestLimit)
	}
	now := s.now()
	for key, value := range s.mailboxFailures {
		if now.Sub(value.at) >= time.Minute {
			delete(s.mailboxFailures, key)
		}
	}
	b, exists := s.mailboxFailures[bucket]
	if !exists {
		if len(s.mailboxFailures) >= 256 {
			return 429, nil, nil
		}
		b.at = now
	}
	b.count++
	s.mailboxFailures[bucket] = b
	if b.count == 32 {
		_, err := tx.Exec(`INSERT INTO mailbox_failures(id,until) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until`, bucket, b.at.Add(time.Minute).UnixMilli())
		if err != nil {
			return 500, nil, err
		}
	}
	return 403, nil, nil
}
