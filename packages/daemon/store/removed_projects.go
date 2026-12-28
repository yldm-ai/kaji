//go:build !js

package store

import (
	"database/sql"
	"errors"
)

// A removed project leaves its ID behind at its path. A project added there again takes it over, and with it the boards, workspaces and usage that were kept.
const removedProjectsSchema = `
CREATE TABLE IF NOT EXISTS removed_projects (
	path TEXT PRIMARY KEY,
	id TEXT NOT NULL
);
`

func (s *Store) migrateRemovedProjects() error {
	_, err := s.db.Exec(removedProjectsSchema)
	return err
}

// removedProjectID returns the ID of the project that was last removed at path, or "". An ID that is in use again, such as by a project that moved to another folder, is not given twice.
func (s *Store) removedProjectID(path string) (string, error) {
	var id string
	err := s.roDB().QueryRow(`SELECT id FROM removed_projects WHERE path = ? AND id NOT IN (SELECT id FROM projects)`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
