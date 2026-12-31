//go:build !js

package store

import (
	"database/sql"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Decided arenas: who took part and whose work was kept.
const arenaSchema = `
CREATE TABLE IF NOT EXISTS arena_results (
	group_id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	decided_at INTEGER NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_arena_results_project ON arena_results(project_id, decided_at);
`

// maxArenaResults bounds the results the standings are counted from, so that they follow how the agents do lately.
const maxArenaResults = 500

func (s *Store) migrateArena() error {
	_, err := s.db.Exec(arenaSchema)
	return err
}

// SaveArenaResult records a decided arena, in place of an earlier record of the same one.
func (s *Store) SaveArenaResult(r protocol.ArenaResult) error {
	pb, b, err := encodePooledJSON(&r)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stmts != nil && s.stmts.saveArenaResult != nil {
		_, err = s.stmts.saveArenaResult.Exec(r.GroupID, r.ProjectID, r.DecidedAt.UnixNano(), bytesToString(b))
	} else {
		_, err = s.db.Exec(`INSERT INTO arena_results(group_id, project_id, decided_at, data) VALUES (?, ?, ?, ?) ON CONFLICT(group_id) DO UPDATE SET decided_at = excluded.decided_at, data = excluded.data`, r.GroupID, r.ProjectID, r.DecidedAt.UnixNano(), bytesToString(b))
	}
	return err
}

// ArenaResults returns the latest decided arenas of a project, or of all projects with an empty id, newest first.
func (s *Store) ArenaResults(projectID string) ([]protocol.ArenaResult, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if projectID == "" {
		if s.stmts != nil && s.stmts.arenaResultsAll != nil {
			rows, err = s.stmts.arenaResultsAll.Query(maxArenaResults)
		} else {
			rows, err = s.roDB().Query(`SELECT group_id, data FROM arena_results ORDER BY decided_at DESC LIMIT ?`, maxArenaResults)
		}
	} else {
		if s.stmts != nil && s.stmts.arenaResultsByProject != nil {
			rows, err = s.stmts.arenaResultsByProject.Query(projectID, maxArenaResults)
		} else {
			rows, err = s.roDB().Query(`SELECT group_id, data FROM arena_results WHERE project_id = ? ORDER BY decided_at DESC LIMIT ?`, projectID, maxArenaResults)
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ArenaResult
	var id string
	var raw []byte
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var r protocol.ArenaResult
		if err := unmarshalStoreJSON(raw, &r); err != nil {
			s.tellUnreadable("arena_results", id, err)
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
