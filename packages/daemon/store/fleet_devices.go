//go:build !js

package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// What a user did to a paired device since it was paired. A revoked one keeps its row for good: without it, a daemon that was offline would bring the device back. learned marks a device that another daemon of the fleet told of.
const fleetDevicesSchema = `
CREATE TABLE IF NOT EXISTS access_changes (
	principal_id TEXT PRIMARY KEY,
	changed_at INTEGER NOT NULL DEFAULT 0,
	revoked INTEGER NOT NULL DEFAULT 0,
	learned INTEGER NOT NULL DEFAULT 0
);
`

// FleetDevices returns every paired device and every one that was revoked, in the order of their IDs. Outside MCP clients and links to the control pages are for one computer and not among them.
func (s *Store) FleetDevices() ([]protocol.FleetDevice, error) {
	rows, err := s.roDB().Query(`
		SELECT p.id, p.data, c.token_hash, coalesce(a.changed_at, 0), 0 FROM access_principals p
			JOIN access_credentials c ON c.principal_id = p.id
			LEFT JOIN access_changes a ON a.principal_id = p.id
			WHERE CASE WHEN json_valid(p.data) THEN coalesce(json_extract(p.data, '$.kind'), '') = '' ELSE 1 END
		UNION ALL SELECT principal_id, '', '', changed_at, 1 FROM access_changes WHERE revoked
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.FleetDevice
	for rows.Next() {
		var d protocol.FleetDevice
		var raw []byte
		if err := rows.Scan(&d.ID, &raw, &d.TokenHash, &d.ChangedAt, &d.Revoked); err != nil {
			return nil, err
		}
		if !d.Revoked {
			var p protocol.AccessPrincipal
			if err := unmarshalStoreJSON(raw, &p); err != nil {
				s.tellUnreadable("access_principals", d.ID, err)
				continue
			}
			d.Name, d.Permissions, d.ClientType, d.CreatedAt, d.ExpiresAt = p.Name, p.Permissions, p.ClientType, p.CreatedAt, p.ExpiresAt
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MergeFleetDevice takes over what another daemon says of a device where that is news, and reports whether it was.
func (s *Store) MergeFleetDevice(d protocol.FleetDevice) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var changedAt int64
	var revoked bool
	if err := tx.QueryRow(`SELECT changed_at, revoked FROM access_changes WHERE principal_id = ?`, d.ID).Scan(&changedAt, &revoked); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var raw []byte
	err = tx.QueryRow(`SELECT data FROM access_principals WHERE id = ?`, d.ID).Scan(&raw)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var p protocol.AccessPrincipal
	if known {
		if err := unmarshalStoreJSON(raw, &p); err != nil {
			return false, err
		}
		if p.Kind != "" {
			return false, nil
		}
	}
	switch {
	case !revoked && !d.Revoked && known && p.Name == "" && d.Name != "" && d.ChangedAt <= changedAt:
		// It gave its name to the other daemon, which is no change by a user.
		p.Name = d.Name
		data, err := json.Marshal(p)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(`UPDATE access_principals SET data = ? WHERE id = ?`, string(data), d.ID); err != nil {
			return false, err
		}
	case revoked, !d.Revoked && known && d.ChangedAt <= changedAt:
		return false, nil
	case d.Revoked:
		if err := revokeTx(tx, d.ID, d.ChangedAt); err != nil {
			return false, err
		}
	default:
		p.ID, p.Name, p.Permissions, p.ClientType, p.CreatedAt, p.ExpiresAt = d.ID, cmp.Or(d.Name, p.Name), protocol.NormalizePermissions(d.Permissions), d.ClientType, d.CreatedAt, d.ExpiresAt
		pb, b, err := encodePooledJSON(&p)
		if err != nil {
			return false, err
		}
		dataStr := bytesToString(b)
		putPooledJSON(pb)
		if known {
			_, err = tx.Exec(`UPDATE access_principals SET data = ? WHERE id = ?`, dataStr, d.ID)
		} else if _, err = tx.Exec(`INSERT INTO access_principals(id, data, created_at) VALUES (?, ?, ?)`, d.ID, dataStr, d.CreatedAt.UnixNano()); err == nil {
			_, err = tx.Exec(`INSERT INTO access_credentials(token_hash, principal_id, created_at) VALUES (?, ?, ?)`, d.TokenHash, d.ID, d.CreatedAt.UnixNano())
		}
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(`INSERT INTO access_changes(principal_id, changed_at, learned) VALUES (?, ?, ?)
			ON CONFLICT(principal_id) DO UPDATE SET changed_at = excluded.changed_at`, d.ID, d.ChangedAt, !known); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if s.cache != nil {
		s.cache.clearCredPrincipals()
	}
	return true, nil
}

// revokeTx deletes a principal with its credentials and remembers that.
func revokeTx(tx *sql.Tx, id string, at int64) error {
	if _, err := tx.Exec(`DELETE FROM access_credentials WHERE principal_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM access_principals WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO access_changes(principal_id, changed_at, revoked) VALUES (?, ?, 1)
		ON CONFLICT(principal_id) DO UPDATE SET changed_at = max(changed_at, excluded.changed_at), revoked = 1`, id, at)
	return err
}

// ForgetFleetDevices deletes the devices that were paired with other computers and returns their IDs. A computer that joins again hears of them anew.
func (s *Store) ForgetFleetDevices() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT principal_id FROM access_changes WHERE learned AND NOT revoked`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(ids) == 0 {
		return nil, err
	}
	for _, q := range []string{
		`DELETE FROM access_credentials WHERE principal_id IN (SELECT principal_id FROM access_changes WHERE learned AND NOT revoked)`,
		`DELETE FROM access_principals WHERE id IN (SELECT principal_id FROM access_changes WHERE learned AND NOT revoked)`,
		`DELETE FROM access_changes WHERE learned AND NOT revoked`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.clearCredPrincipals()
	}
	return ids, nil
}

// ChangePrincipal saves what a user changed about a principal. It outdates earlier changes even if the clock that dated them was ahead.
func (s *Store) ChangePrincipal(p protocol.AccessPrincipal) error {
	if err := s.SavePrincipal(p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO access_changes(principal_id, changed_at) VALUES (?, ?)
		ON CONFLICT(principal_id) DO UPDATE SET changed_at = max(changed_at + 1, excluded.changed_at)`, p.ID, time.Now().UnixMilli())
	return err
}
