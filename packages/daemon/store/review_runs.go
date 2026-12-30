//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const reviewRunsSchema = `
CREATE TABLE IF NOT EXISTS review_runs (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	reviewer_session_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_review_runs_ws ON review_runs(workspace_id, created_at);
CREATE INDEX IF NOT EXISTS idx_review_runs_reviewer ON review_runs(reviewer_session_id);
CREATE INDEX IF NOT EXISTS idx_review_runs_reviewer_created ON review_runs(reviewer_session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_review_runs_status ON review_runs(status, created_at);
`

func (s *Store) migrateReviewRuns() error {
	_, err := s.db.Exec(reviewRunsSchema)
	return err
}

// SaveReviewRun inserts or replaces a review run; a new run gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveReviewRun(r protocol.ReviewRun) (protocol.ReviewRun, error) {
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
	if s.stmts != nil && s.stmts.upsertReviewRun != nil {
		_, err = s.stmts.upsertReviewRun.Exec(r.ID, r.WorkspaceID, r.SessionID, r.ReviewerSessionID, string(r.Status), bytesToString(b), r.CreatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO review_runs(id, workspace_id, session_id, reviewer_session_id, status, data, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, session_id=excluded.session_id, reviewer_session_id=excluded.reviewer_session_id, status=excluded.status, data=excluded.data
		`, r.ID, r.WorkspaceID, r.SessionID, r.ReviewerSessionID, string(r.Status), bytesToString(b), r.CreatedAt.UnixNano())
	}
	return r, err
}

// GetReviewRun returns one run by ID.
func (s *Store) GetReviewRun(id string) (protocol.ReviewRun, bool, error) {
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.getReviewRunByID != nil {
		err = s.stmts.getReviewRunByID.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM review_runs WHERE id = ? ORDER BY created_at DESC LIMIT 1`, id).Scan(&raw)
	}
	return decodeReviewRunRow(raw, err)
}

// ReviewRunByReviewer returns the run whose reviewer session is sessionID.
func (s *Store) ReviewRunByReviewer(sessionID string) (protocol.ReviewRun, bool, error) {
	var raw []byte
	var err error
	if s.stmts != nil && s.stmts.getReviewRunByReviewer != nil {
		err = s.stmts.getReviewRunByReviewer.QueryRow(sessionID).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM review_runs WHERE reviewer_session_id = ? ORDER BY created_at DESC LIMIT 1`, sessionID).Scan(&raw)
	}
	return decodeReviewRunRow(raw, err)
}

func decodeReviewRunRow(raw []byte, err error) (protocol.ReviewRun, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ReviewRun{}, false, nil
	}
	if err != nil {
		return protocol.ReviewRun{}, false, err
	}
	var r protocol.ReviewRun
	return r, true, unmarshalStoreJSON(raw, &r)
}

// ListReviewRuns returns a workspace's newest runs first, at most limit of them.
func (s *Store) ListReviewRuns(workspaceID string, limit int) ([]protocol.ReviewRun, error) {
	return queryJSON[protocol.ReviewRun](s, "review_runs", `SELECT id, data FROM review_runs WHERE workspace_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, workspaceID, limit)
}

// ListRunningReviewRuns returns every run whose reviewer is still working, oldest first.
func (s *Store) ListRunningReviewRuns() ([]protocol.ReviewRun, error) {
	return queryJSON[protocol.ReviewRun](s, "review_runs", `SELECT id, data FROM review_runs WHERE status = ? ORDER BY created_at ASC`, string(protocol.ReviewStatusRunning))
}

// ListPendingReviewSends returns the done runs waiting to send their findings to an idle session, oldest first.
func (s *Store) ListPendingReviewSends() ([]protocol.ReviewRun, error) {
	return queryJSON[protocol.ReviewRun](s, "review_runs", `SELECT id, data FROM review_runs WHERE status = ? AND CASE WHEN json_valid(data) THEN json_extract(data, '$.sendPending') = 1 ELSE 0 END ORDER BY created_at ASC`, string(protocol.ReviewStatusDone))
}
