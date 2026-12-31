//go:build !js

package store

import (
	"database/sql"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const sessionPRRefsSchema = `
CREATE TABLE IF NOT EXISTS session_pr_refs (
	session_id TEXT NOT NULL,
	url TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (session_id, url)
);
CREATE INDEX IF NOT EXISTS idx_session_pr_refs_url ON session_pr_refs(url);
`

func (s *Store) migrateSessionPRRefs() error {
	_, err := s.db.Exec(sessionPRRefsSchema)
	return err
}

// SaveSessionPRRef inserts or replaces one change request linked to a session.
func (s *Store) SaveSessionPRRef(ref protocol.SessionPRRef) error {
	pb, b, err := encodePooledJSON(&ref)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().UnixNano()
	if s.stmts != nil && s.stmts.upsertSessionPRRef != nil {
		_, err = s.stmts.upsertSessionPRRef.Exec(ref.SessionID, ref.URL, bytesToString(b), now)
	} else {
		_, err = s.db.Exec(`
			INSERT INTO session_pr_refs(session_id, url, data, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(session_id, url) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, ref.SessionID, ref.URL, bytesToString(b), now)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateSessionPRRefs(ref.SessionID)
	}
	return err
}

// ListSessionPRRefs returns the change requests linked to sessionID in the order they were first seen, or every session's when sessionID is empty.
func (s *Store) ListSessionPRRefs(sessionID string) ([]protocol.SessionPRRef, error) {
	if sessionID != "" {
		var cacheGen uint64
		if s.cache != nil {
			if refs, hit, gen := s.cache.getSessionPRRefs(sessionID); hit {
				return refs, nil
			} else {
				cacheGen = gen
			}
		}
		var (
			rows *sql.Rows
			err  error
		)
		if s.stmts != nil && s.stmts.listSessionPRRefsBySess != nil {
			rows, err = s.stmts.listSessionPRRefsBySess.Query(sessionID)
		} else {
			rows, err = s.roDB().Query(`SELECT session_id, url, data FROM session_pr_refs WHERE session_id = ? ORDER BY rowid ASC`, sessionID)
		}
		if err != nil {
			return nil, err
		}
		out, _, err := s.scanSessionPRRefsRows(rows)
		if err == nil && s.cache != nil {
			s.cache.setSessionPRRefs(sessionID, cacheGen, out)
		}
		return out, err
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listSessionPRRefsAll != nil {
		rows, err = s.stmts.listSessionPRRefsAll.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT session_id, url, data FROM session_pr_refs ORDER BY rowid ASC`)
	}
	if err != nil {
		return nil, err
	}
	out, _, err := s.scanSessionPRRefsRows(rows)
	return out, err
}

// ListSessionPRRefsByURL returns every session's link to one change request.
func (s *Store) ListSessionPRRefsByURL(url string) ([]protocol.SessionPRRef, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listSessionPRRefsByURL != nil {
		rows, err = s.stmts.listSessionPRRefsByURL.Query(url)
	} else {
		rows, err = s.roDB().Query(`SELECT session_id, url, data FROM session_pr_refs WHERE url = ? ORDER BY rowid ASC`, url)
	}
	if err != nil {
		return nil, err
	}
	out, _, err := s.scanSessionPRRefsRows(rows)
	return out, err
}

// UnreadableSessionPRRefs returns the addresses of the change requests linked to sessionID whose records do not parse. ListSessionPRRefs leaves these out.
func (s *Store) UnreadableSessionPRRefs(sessionID string) ([]string, error) {
	rows, err := s.roDB().Query(`SELECT session_id, url, data FROM session_pr_refs WHERE session_id = ? ORDER BY rowid ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	_, unreadable, err := s.scanSessionPRRefsRows(rows)
	return unreadable, err
}

// scanSessionPRRefsRows reads links and sets aside the addresses of those whose record does not parse.
func (s *Store) scanSessionPRRefsRows(rows *sql.Rows) (out []protocol.SessionPRRef, unreadable []string, err error) {
	defer rows.Close()
	var sessionID, url, raw sql.RawBytes
	scanArgs := []any{&sessionID, &url, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		var ref protocol.SessionPRRef
		if err := unmarshalStoreJSON(raw, &ref); err != nil {
			s.tellUnreadable("session_pr_refs", string(sessionID)+" "+string(url), err)
			unreadable = append(unreadable, string(url))
			continue
		}
		out = append(out, ref)
	}
	return out, unreadable, rows.Err()
}

// DeleteSessionPRRefs drops every change request link of a session.
func (s *Store) DeleteSessionPRRefs(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.deleteSessionPRRefs != nil {
		_, err = s.stmts.deleteSessionPRRefs.Exec(sessionID)
	} else {
		_, err = s.db.Exec(`DELETE FROM session_pr_refs WHERE session_id = ?`, sessionID)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateSessionPRRefs(sessionID)
	}
	return err
}
