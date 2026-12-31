//go:build !js

package store

import "time"

// PushedNotification is a notification that push devices may still show. It names what it is about and says nothing of its text.
type PushedNotification struct {
	// Target is "session:<id>" or "terminal:<id>", and has one notification at a time.
	Target string
	// ID is the notification ID that the devices know it by.
	ID string
	// Reason is the attention it was sent for.
	Reason string
	At     time.Time
}

func (s *Store) migratePushedNotifications() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS pushed_notifications (
	target TEXT PRIMARY KEY,
	notification_id TEXT NOT NULL,
	reason TEXT NOT NULL,
	pushed_at INTEGER NOT NULL
);
`)
	return err
}

// SavePushedNotification notes a notification in place of the one that its target had.
func (s *Store) SavePushedNotification(n PushedNotification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT OR REPLACE INTO pushed_notifications(target, notification_id, reason, pushed_at) VALUES (?, ?, ?, ?)`, n.Target, n.ID, n.Reason, n.At.UnixNano())
	return err
}

// PushedNotifications returns the notifications that were not taken back, the oldest first.
func (s *Store) PushedNotifications() ([]PushedNotification, error) {
	rows, err := s.db.Query(`SELECT target, notification_id, reason, pushed_at FROM pushed_notifications ORDER BY pushed_at, target`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushedNotification
	for rows.Next() {
		var n PushedNotification
		var at int64
		if err := rows.Scan(&n.Target, &n.ID, &n.Reason, &at); err != nil {
			return nil, err
		}
		n.At = time.Unix(0, at).UTC()
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeletePushedNotification forgets n, unless its target got another one since.
func (s *Store) DeletePushedNotification(n PushedNotification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM pushed_notifications WHERE target = ? AND pushed_at = ?`, n.Target, n.At.UnixNano())
	return err
}
