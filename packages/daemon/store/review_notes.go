//go:build !js

package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const reviewNotesSchema = `
CREATE TABLE IF NOT EXISTS review_notes (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_review_notes_ws ON review_notes(workspace_id, created_at);
`

func (s *Store) migrateReviewNotes() error {
	_, err := s.db.Exec(reviewNotesSchema)
	return err
}

// SaveReviewNote inserts or replaces a diff review note; a new note gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveReviewNote(n protocol.ReviewNote) (protocol.ReviewNote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	n.UpdatedAt = now
	// Outdated is computed on each fetch, never stored.
	n.Outdated = false
	pb, raw, err := encodePooledJSON(&n)
	if err != nil {
		return n, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertReviewNote != nil {
		_, err = s.stmts.upsertReviewNote.Exec(n.ID, n.WorkspaceID, bytesToString(raw), n.CreatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO review_notes(id, workspace_id, data, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, data=excluded.data
		`, n.ID, n.WorkspaceID, bytesToString(raw), n.CreatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setReviewNote(n)
	}
	return n, err
}

// GetReviewNote returns one note by ID.
func (s *Store) GetReviewNote(id string) (protocol.ReviewNote, bool, error) {
	var gen uint64
	if s.cache != nil {
		if n, ok, g := s.cache.getReviewNote(id); ok {
			return n, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw string
		err error
	)
	if s.stmts != nil && s.stmts.getReviewNote != nil {
		err = s.stmts.getReviewNote.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM review_notes WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ReviewNote{}, false, nil
	}
	if err != nil {
		return protocol.ReviewNote{}, false, err
	}
	var n protocol.ReviewNote
	if err := unmarshalStoreJSONString(raw, &n); err != nil {
		return n, true, err
	}
	if s.cache != nil {
		s.cache.cacheReviewNoteRead(gen, n)
	}
	return n, true, nil
}

// ListReviewNotes returns a workspace's notes in the order they were written.
func (s *Store) ListReviewNotes(workspaceID string) ([]protocol.ReviewNote, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getReviewNotesByWS(workspaceID); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listReviewNotes != nil {
		rows, err = s.stmts.listReviewNotes.Query(workspaceID)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM review_notes WHERE workspace_id = ? ORDER BY created_at ASC, rowid ASC`, workspaceID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	var out []protocol.ReviewNote
	var id, raw string
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out = append(out, protocol.ReviewNote{})
		if err := unmarshalStoreJSONStringWith(bp, raw, &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			s.tellUnreadable("review_notes", id, err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setReviewNotesByWS(workspaceID, gen, out)
	}
	return out, nil
}

// DeleteReviewNotes deletes a workspace's notes with ids, or all of them when ids is empty.
func (s *Store) DeleteReviewNotes(workspaceID string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if len(ids) == 0 {
		if s.stmts != nil && s.stmts.deleteReviewNotesWS != nil {
			_, err = s.stmts.deleteReviewNotesWS.Exec(workspaceID)
		} else {
			_, err = s.db.Exec(`DELETE FROM review_notes WHERE workspace_id = ?`, workspaceID)
		}
	} else {
		args := make([]any, 0, len(ids)+1)
		args = append(args, workspaceID)
		for _, id := range ids {
			args = append(args, id)
		}
		_, err = s.db.Exec(`DELETE FROM review_notes WHERE workspace_id = ? AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	}
	if err == nil && s.cache != nil {
		s.cache.deleteReviewNotes(workspaceID, ids)
	}
	return err
}
