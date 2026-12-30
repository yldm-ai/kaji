//go:build !js

package store

import (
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

// ListNodeCredentials returns every credential, the newest first.
func (s *Store) ListNodeCredentials() ([]protocol.NodeCredential, error) {
	rows, err := s.roDB().Query(`SELECT data FROM node_credentials ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.NodeCredential
	var data []byte
	scanArgs := []any{&data}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var c protocol.NodeCredential
		if err := unmarshalStoreJSON(data, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
