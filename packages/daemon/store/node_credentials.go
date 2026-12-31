//go:build !js

package store

import (
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Credentials this daemon issued to nodes, without their values. A row is written before the credential exists, so none is forgotten when an answer is lost, and stays after its end as the record of who had what.
const nodeCredentialsSchema = `
CREATE TABLE IF NOT EXISTS node_credentials (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);
`

func (s *Store) migrateNodeCredentials() error {
	_, err := s.db.Exec(nodeCredentialsSchema)
	return err
}

// SaveNodeCredential inserts or replaces one credential.
func (s *Store) SaveNodeCredential(c protocol.NodeCredential) error {
	pb, b, err := encodePooledJSON(&c)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO node_credentials(id, data) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`, c.ID, bytesToString(b))
	return err
}

// DeleteNodeCredential drops a credential that never came to be.
func (s *Store) DeleteNodeCredential(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM node_credentials WHERE id = ?`, id)
	return err
}

// ListNodeCredentials returns every credential, the newest first. One whose record does not parse may still work and could belong to any node, so it is an error, next to which the others are returned.
func (s *Store) ListNodeCredentials() ([]protocol.NodeCredential, error) {
	rows, err := s.roDB().Query(`SELECT id, data FROM node_credentials ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.NodeCredential
	var damaged error
	var id string
	var data []byte
	scanArgs := []any{&id, &data}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var c protocol.NodeCredential
		if err := unmarshalStoreJSON(data, &c); err != nil {
			s.tellUnreadable("node_credentials", id, err)
			damaged = errors.Join(damaged, fmt.Errorf("the record %s of a credential of a node is damaged and cannot be read: %w", id, err))
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(damaged, rows.Err())
}
