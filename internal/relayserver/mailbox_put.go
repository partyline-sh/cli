package relayserver

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"math"
)

func mailboxSequence(raw json.RawMessage) (int64, bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	n, ok := v.(float64)
	if !ok || n < 0 || n > 9007199254740991 || math.Trunc(n) != n {
		return 0, false
	}
	return int64(n), true
}

func (s *Server) mailboxPut(tx *sql.Tx, b mailboxRequest, p mailboxPosition) (int, any, error) {
	var wire []struct {
		Seq  json.RawMessage `json:"seq"`
		Data string          `json:"data"`
	}
	if json.Unmarshal(b.Envelopes, &wire) != nil || len(wire) == 0 || len(wire) > 128 {
		return 403, nil, nil
	}
	rows := make([]mailboxEnvelope, 0, len(wire))
	for _, row := range wire {
		seq, ok := mailboxSequence(row.Seq)
		if !ok || seq == 0 || len(row.Data) > 43692 {
			return 403, nil, nil
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(row.Data)
		if err != nil || len(raw) == 0 || len(raw) > 32768 || base64.StdEncoding.EncodeToString(raw) != row.Data {
			return 403, nil, nil
		}
		rows = append(rows, mailboxEnvelope{Seq: seq, Data: row.Data, size: int64(len(raw))})
	}
	high := p.High
	fresh := []mailboxEnvelope{}
	var added int64
	for _, row := range rows {
		if row.Seq <= max(p.Ack, p.Lost) {
			continue
		}
		if row.Seq <= high {
			var old string
			for _, candidate := range fresh {
				if candidate.Seq == row.Seq {
					old = candidate.Data
					break
				}
			}
			if old == "" {
				err := tx.QueryRow("SELECT data FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq=?", b.ID, b.Phone, row.Seq).Scan(&old)
				if err != nil && err != sql.ErrNoRows {
					return 500, nil, err
				}
			}
			if old != row.Data {
				return 409, "sequence conflict", nil
			}
		} else {
			if row.Seq != high+1 {
				return 409, "sequence gap", nil
			}
			high = row.Seq
			fresh = append(fresh, row)
			added += row.size
		}
	}
	if len(fresh) > 0 {
		_, err := tx.Exec(`INSERT INTO mailbox(machine,phone,high,bytes) VALUES(?,?,?,?) ON CONFLICT(machine,phone)
  DO UPDATE SET high=excluded.high,bytes=mailbox.bytes+excluded.bytes`, b.ID, b.Phone, high, added)
		if err != nil {
			return 500, nil, err
		}
		for _, row := range fresh {
			if _, err = tx.Exec("INSERT INTO mailbox_envelopes(machine,phone,seq,data,size,at) VALUES(?,?,?,?,?,?)", b.ID, b.Phone, row.Seq, row.Data, row.size, s.now().UnixMilli()); err != nil {
				return 500, nil, err
			}
		}
	}
	if err := trimMailbox(tx, b.ID, b.Phone, p.Bytes+added); err != nil {
		return 500, nil, err
	}
	return 200, map[string]int64{"high": high}, nil
}
