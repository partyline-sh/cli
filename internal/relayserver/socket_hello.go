package relayserver

import (
	"encoding/hex"
	"encoding/json"
	"time"
	"unicode/utf8"
)

func (s *Server) hello(p *peer, data []byte) bool {
	// Registration stays ordered with revocation, but storage never owns s.mu.
	s.registrationMu.Lock()
	defer s.registrationMu.Unlock()
	if data[0] != 1 || len(data) > 4096 || !utf8.Valid(data[17:]) || !s.now().Before(p.deadline) {
		return false
	}
	id := hex.EncodeToString(data[1:17])
	var b struct {
		Role, Token, Machine string
		Min, Max             int
	}
	if json.Unmarshal(data[17:], &b) != nil || b.Min != 1 || b.Max != 1 || !secretPattern.MatchString(b.Token) {
		return false
	}
	var expiresAt time.Time
	switch b.Role {
	case "machine":
		if !s.authenticated(id, b.Token) {
			return false
		}
	case "phone":
		if !idPattern.MatchString(b.Machine) {
			return false
		}
		var found string
		if s.db.QueryRow("SELECT phone FROM devices WHERE machine=? AND phone=? AND hash=?", b.Machine, id, Digest(b.Token)).Scan(&found) != nil {
			return false
		}
	case "invite":
		var expires int64
		if s.db.QueryRow("DELETE FROM device_invites WHERE hash=? AND route=? AND expires>? RETURNING machine,expires", Digest(b.Token), id, s.now().UnixMilli()).Scan(&b.Machine, &expires) != nil {
			return false
		}
		expiresAt = time.UnixMilli(expires)
	default:
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[p]; !ok || !s.now().Before(p.deadline) {
		return false
	}
	p.expires = expiresAt
	for old := range s.peers {
		if old != p && old.id == id && old.role == b.Role && (b.Role != "phone" || old.machine == b.Machine) {
			s.removeLocked(old)
		}
	}
	p.id, p.role, p.machine = id, b.Role, b.Machine
	s.binaryLocked(p, frame(1, id, map[string]any{"ok": true, "version": 1}))
	return true
}
