//go:build !js

package store

import (
	"strconv"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// accessLogKept bounds the access log; the oldest entries go first.
	accessLogKept = 10000
	// accessLogPage and accessLogMaxPage are how many entries one read returns.
	accessLogPage    = 100
	accessLogMaxPage = 1000
)

const accessLogSchema = `
CREATE TABLE IF NOT EXISTS access_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	principal_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS access_log_principal ON access_log(principal_id, id);
CREATE INDEX IF NOT EXISTS access_log_session ON access_log(session_id, id);
`

// AddAccessLog appends to the access log. It names no other table, so an entry outlives the device and the session it is about.
func (s *Store) AddAccessLog(e protocol.AccessLogEntry) error {
	e.ID = 0 // the row has it
	pb, b, err := encodePooledJSON(&e)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`INSERT INTO access_log(principal_id, session_id, data) VALUES (?, ?, ?)`, e.By.PrincipalID, e.SessionID, bytesToString(b))
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM access_log WHERE id <= ?`, id-accessLogKept)
	return err
}

// ListAccessLog returns the matching entries of the access log, newest first.
func (s *Store) ListAccessLog(req protocol.AccessLogRequest) ([]protocol.AccessLogEntry, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = accessLogPage
	}
	rows, err := s.roDB().Query(`
		SELECT id, data FROM access_log
		WHERE (?1 = '' OR principal_id = ?1) AND (?2 = '' OR session_id = ?2) AND (?3 = 0 OR id < ?3)
		ORDER BY id DESC LIMIT ?4
	`, req.PrincipalID, req.SessionID, max(req.Before, 0), min(limit, accessLogMaxPage))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.AccessLogEntry{}
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var e protocol.AccessLogEntry
		if err := unmarshalStoreJSON(raw, &e); err != nil {
			s.tellUnreadable("access_log", strconv.FormatInt(id, 10), err)
			continue
		}
		e.ID = id
		out = append(out, e)
	}
	return out, rows.Err()
}
