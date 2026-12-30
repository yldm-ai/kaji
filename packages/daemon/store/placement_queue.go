//go:build !js

package store

import (
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Work that waits for a host, one row each until it has started or failed.
const placementQueueSchema = `
CREATE TABLE IF NOT EXISTS placement_queue (
	key TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	queued_at INTEGER NOT NULL
);
`

// QueuedPlacement is what it takes to go on looking for a host after a restart.
type QueuedPlacement struct {
	Key       string                          `json:"key"`
	Request   protocol.CreateWorkspaceRequest `json:"request"`
	CreatedBy protocol.WorkspaceProvenance    `json:"createdBy,omitempty"`
	// OpenRepos is the one of Request, which is not written with it.
	OpenRepos bool `json:"openRepos,omitempty"`
}

func (s *Store) migratePlacementQueue() error {
	_, err := s.db.Exec(placementQueueSchema)
	return err
}

// SaveQueuedPlacement keeps q until DeleteQueuedPlacement. One that is there already stays as it is.
func (s *Store) SaveQueuedPlacement(q QueuedPlacement) error {
	pb, b, err := encodePooledJSON(&q)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO placement_queue(key, data, queued_at) VALUES (?, ?, ?) ON CONFLICT(key) DO NOTHING`, q.Key, bytesToString(b), time.Now().UnixNano())
	return err
}

func (s *Store) DeleteQueuedPlacement(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM placement_queue WHERE key = ?`, key)
	return err
}

// ListQueuedPlacements returns the waiting work, the oldest first. Rows that cannot be read are left out and named in the error.
func (s *Store) ListQueuedPlacements() ([]QueuedPlacement, error) {
	rows, err := s.roDB().Query(`SELECT key, data FROM placement_queue ORDER BY queued_at, key`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []QueuedPlacement
	var bad error
	var key string
	var raw []byte
	scanArgs := []any{&key, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return out, errors.Join(bad, err)
		}
		var q QueuedPlacement
		if err := unmarshalStoreJSON(raw, &q); err != nil {
			bad = errors.Join(bad, fmt.Errorf("queued work %s: %w", key, err))
			continue
		}
		out = append(out, q)
	}
	return out, errors.Join(bad, rows.Err())
}
