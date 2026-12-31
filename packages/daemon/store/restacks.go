//go:build !js

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const restacksSchema = `
CREATE TABLE IF NOT EXISTS restacks (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_restacks_status ON restacks(status, created_at);
CREATE INDEX IF NOT EXISTS idx_restacks_ws ON restacks(workspace_id);
`

func (s *Store) migrateRestacks() error {
	_, err := s.db.Exec(restacksSchema)
	return err
}

// SaveRestack inserts or replaces a restack; a new one gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveRestack(r protocol.Restack) (protocol.Restack, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	pb, b, err := encodePooledJSON(&r)
	if err != nil {
		return r, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertRestack != nil {
		_, err = s.stmts.upsertRestack.Exec(r.ID, r.WorkspaceID, string(r.Status), bytesToString(b), r.CreatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO restacks(id, workspace_id, status, data, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, status=excluded.status, data=excluded.data
		`, r.ID, r.WorkspaceID, string(r.Status), bytesToString(b), r.CreatedAt.UnixNano())
	}
	return r, err
}

// GetRestack returns one restack by ID.
func (s *Store) GetRestack(id string) (protocol.Restack, bool, error) {
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.getRestack != nil {
		err = s.stmts.getRestack.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM restacks WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Restack{}, false, nil
	}
	if err != nil {
		return protocol.Restack{}, false, err
	}
	var r protocol.Restack
	return r, true, unmarshalStoreJSON(raw, &r)
}

// ListPendingRestacks returns the restacks still waiting for their session's turn to end, oldest first.
func (s *Store) ListPendingRestacks() ([]protocol.Restack, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listPendingRestacks != nil {
		rows, err = s.stmts.listPendingRestacks.Query(string(protocol.RestackPending))
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM restacks WHERE status = ? ORDER BY created_at ASC, rowid ASC`, string(protocol.RestackPending))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Restack
	var id string
	var raw []byte
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var r protocol.Restack
		if err := unmarshalStoreJSON(raw, &r); err != nil {
			s.tellUnreadable("restacks", id, err)
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteRestack removes a restack.
func (s *Store) DeleteRestack(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM restacks WHERE id = ?`, id)
	return err
}

// FindTimelineRowByItemID returns the active timeline row of sessionID whose item has itemID, such as the user row of a prompt sent with a client message ID.
func (s *Store) FindTimelineRowByItemID(sessionID, itemID string) (protocol.TimelineRow, bool, error) {
	if itemID == "" {
		return protocol.TimelineRow{}, false, nil
	}
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.findTimelineByItemID != nil {
		q, err = s.stmts.findTimelineByItemID.Query(sessionID, itemID)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND item_id != '' AND item_id = ? AND retired = 0 ORDER BY seq DESC LIMIT 1`, sessionID, itemID)
	}
	if err != nil {
		return protocol.TimelineRow{}, false, err
	}
	rows, err := s.scanTimelineRows(sessionID, q, 1)
	if err != nil || len(rows) == 0 {
		return protocol.TimelineRow{}, false, err
	}
	if rows[0].Item.ID != itemID {
		return protocol.TimelineRow{}, false, fmt.Errorf("entry %s of session %s is damaged and cannot be read", itemID, sessionID)
	}
	return rows[0], true, nil
}
