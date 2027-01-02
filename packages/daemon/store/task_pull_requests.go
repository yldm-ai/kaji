//go:build !js

package store

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// task_pull_requests has what the control computer itself read about pull requests that no session keeps up to date, by their canonical URL. It is not written into the records, which belong to other daemons and come from them again.
func (s *Store) migrateTaskPullRequests() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS task_pull_requests (
	url TEXT PRIMARY KEY,
	data TEXT NOT NULL
);
`)
	return err
}

// SaveTaskPullRequests adds pull requests or replaces what is known of them, all or none.
func (s *Store) SaveTaskPullRequests(list []protocol.TaskPullRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range list {
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO task_pull_requests(url, data) VALUES (?, ?)`, p.URL, string(b)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TaskPullRequests returns what the control computer read, by URL, without what cannot be read any more.
func (s *Store) TaskPullRequests() (map[string]protocol.TaskPullRequest, error) {
	rows, err := s.roDB().Query(`SELECT url, data FROM task_pull_requests`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]protocol.TaskPullRequest{}
	for rows.Next() {
		var url, data string
		if err := rows.Scan(&url, &data); err != nil {
			return nil, err
		}
		var p protocol.TaskPullRequest
		if json.Unmarshal([]byte(data), &p) == nil {
			out[url] = p
		}
	}
	return out, rows.Err()
}
