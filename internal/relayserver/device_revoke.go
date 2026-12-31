package relayserver

func (s *Server) revokeDevice(id, phone string) error {
	// Authentication cannot attach a phone after its revocation. Neither path
	// holds the peer lock while waiting for the mailbox's SQLite connection.
	s.registrationMu.Lock()
	defer s.registrationMu.Unlock()
	if _, err := s.db.Exec("DELETE FROM devices WHERE machine=? AND phone=?", id, phone); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.peers {
		if p.role == "phone" && p.machine == id && p.id == phone {
			s.removeLocked(p)
		}
	}
	return nil
}
