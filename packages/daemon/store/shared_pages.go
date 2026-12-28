//go:build !js

package store

import "time"

// SharedPageRow is what the daemon remembers of a page it shared. The rest, such as its views, the pages server knows.
type SharedPageRow struct {
	ID, Address, Title, SessionID, VisualID string
	CreatedAt, ExpiresAt                    time.Time
}

func (s *Store) migrateSharedPages() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS shared_pages (
	id TEXT PRIMARY KEY,
	address TEXT NOT NULL,
	title TEXT NOT NULL,
	session_id TEXT NOT NULL,
	visual_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
`)
	return err
}

// SaveSharedPage adds a page or replaces what is known of it.
func (s *Store) SaveSharedPage(p SharedPageRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT OR REPLACE INTO shared_pages(id, address, title, session_id, visual_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Address, p.Title, p.SessionID, p.VisualID, p.CreatedAt.Unix(), p.ExpiresAt.Unix())
	return err
}

// ListSharedPages returns the pages that the daemon shared, the newest first.
func (s *Store) ListSharedPages() ([]SharedPageRow, error) {
	rows, err := s.db.Query(`SELECT id, address, title, session_id, visual_id, created_at, expires_at FROM shared_pages ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedPageRow
	for rows.Next() {
		var p SharedPageRow
		var created, expires int64
		if err := rows.Scan(&p.ID, &p.Address, &p.Title, &p.SessionID, &p.VisualID, &created, &expires); err != nil {
			return nil, err
		}
		p.CreatedAt, p.ExpiresAt = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteSharedPage forgets a page.
func (s *Store) DeleteSharedPage(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM shared_pages WHERE id = ?`, id)
	return err
}

// ClearSharedPages forgets every page.
func (s *Store) ClearSharedPages() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM shared_pages`)
	return err
}
