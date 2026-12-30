//go:build !js

package store

import (
	"database/sql"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspace mirrors this daemon runs into local checkouts, one row each, so live mirrors resume after a restart.
const mirrorsSchema = `
CREATE TABLE IF NOT EXISTS mirrors (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// MirrorRecord is one mirror with the hash of the checkout's working state right after its last apply, which tells a user's edits apart from the mirror's own.
type MirrorRecord struct {
	Mirror     protocol.MirrorSnapshot `json:"mirror"`
	StatusHash string                  `json:"statusHash,omitempty"`
}

func (s *Store) migrateMirrors() error {
	_, err := s.db.Exec(mirrorsSchema)
	return err
}

// SaveMirror inserts or replaces one mirror.
func (s *Store) SaveMirror(rec MirrorRecord) error {
	pb, b, err := encodePooledJSON(&rec)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().UnixNano()
	if s.stmts != nil && s.stmts.upsertMirror != nil {
		_, err = s.stmts.upsertMirror.Exec(rec.Mirror.ID, bytesToString(b), now)
	} else {
		_, err = s.db.Exec(`
			INSERT INTO mirrors(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, rec.Mirror.ID, bytesToString(b), now)
	}
	return err
}

// DeleteMirror removes a stopped mirror.
func (s *Store) DeleteMirror(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM mirrors WHERE id = ?`, id)
	return err
}

// ListMirrors returns every mirror, oldest first. One whose record does not parse is left out, so that the others go on.
func (s *Store) ListMirrors() ([]MirrorRecord, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listMirrors != nil {
		rows, err = s.stmts.listMirrors.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM mirrors ORDER BY rowid`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MirrorRecord
	var id string
	var raw []byte
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var rec MirrorRecord
		if err := unmarshalStoreJSON(raw, &rec); err != nil {
			s.tellUnreadable("mirrors", id, err)
			continue
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
