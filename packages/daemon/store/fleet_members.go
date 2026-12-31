//go:build !js

package store

import (
	"database/sql"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// When a user last added each daemon to the fleet, removed it and made it the control computer, in Unix milliseconds. Every daemon keeps the highest times it hears of, so all end with the same answer in whatever order they hear them. Rows of removed daemons stay: without them, a daemon that was offline would bring the removed one back.
const fleetMembersSchema = `
CREATE TABLE IF NOT EXISTS fleet_members (
	server_id TEXT PRIMARY KEY,
	name TEXT NOT NULL DEFAULT '',
	joined_at INTEGER NOT NULL DEFAULT 0,
	removed_at INTEGER NOT NULL DEFAULT 0,
	control_at INTEGER NOT NULL DEFAULT 0,
	entry_addresses TEXT NOT NULL DEFAULT '',
	entry_key TEXT NOT NULL DEFAULT '',
	entry_at INTEGER NOT NULL DEFAULT 0
);
`

func (s *Store) migrateFleetMembers() error {
	if _, err := s.db.Exec(fleetMembersSchema); err != nil {
		return err
	}
	for _, c := range [][2]string{{"control_at", "INTEGER NOT NULL DEFAULT 0"}, {"entry_addresses", "TEXT NOT NULL DEFAULT ''"}, {"entry_key", "TEXT NOT NULL DEFAULT ''"}, {"entry_at", "INTEGER NOT NULL DEFAULT 0"}} {
		var has bool
		if err := s.db.QueryRow(`SELECT count(*) > 0 FROM pragma_table_info('fleet_members') WHERE name = ?`, c[0]).Scan(&has); err != nil {
			return err
		}
		if !has {
			if _, err := s.db.Exec(`ALTER TABLE fleet_members ADD COLUMN ` + c[0] + ` ` + c[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// FleetMembers returns every daemon that is or was in the fleet, by serverId, without addresses.
func (s *Store) FleetMembers() (map[string]protocol.FleetMember, error) {
	var gen uint64
	if s.cache != nil {
		if m, ok, g := s.cache.getFleetMembers(); ok {
			return m, nil
		} else {
			gen = g
		}
	}
	return s.loadFleetMembers(gen)
}

// FleetMembersReadOnly returns every daemon that is or was in the fleet, by serverId,
// without cloning the cached map. Callers must not mutate the returned map.
func (s *Store) FleetMembersReadOnly() (map[string]protocol.FleetMember, error) {
	var gen uint64
	if s.cache != nil {
		if m, ok, g := s.cache.getFleetMembersReadOnly(); ok {
			return m, nil
		} else {
			gen = g
		}
	}
	return s.loadFleetMembers(gen)
}

func (s *Store) loadFleetMembers(gen uint64) (map[string]protocol.FleetMember, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listFleetMembers != nil {
		rows, err = s.stmts.listFleetMembers.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT server_id, name, joined_at, removed_at, control_at, entry_addresses, entry_key, entry_at FROM fleet_members`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]protocol.FleetMember, 16)
	var m protocol.FleetMember
	scanArgs := []any{&m.ServerID, &m.Name, &m.JoinedAt, &m.RemovedAt, &m.ControlAt, &m.EntryAddresses, &m.EntryKey, &m.EntryAt}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out[m.ServerID] = m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setFleetMembers(gen, out)
	}
	return out, nil
}

// MergeFleetMember takes over the times of m where they are news, and its name if it has one.
func (s *Store) MergeFleetMember(m protocol.FleetMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.mergeFleetMember != nil {
		_, err = s.stmts.mergeFleetMember.Exec(m.ServerID, m.Name, m.JoinedAt, m.RemovedAt, m.ControlAt, m.EntryAddresses, m.EntryKey, m.EntryAt)
	} else {
		_, err = s.db.Exec(`
		INSERT INTO fleet_members(server_id, name, joined_at, removed_at, control_at, entry_addresses, entry_key, entry_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET
			name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE name END,
			joined_at = max(joined_at, excluded.joined_at),
			removed_at = max(removed_at, excluded.removed_at),
			control_at = max(control_at, excluded.control_at),
			entry_addresses = CASE WHEN excluded.entry_at > entry_at THEN excluded.entry_addresses ELSE entry_addresses END,
			entry_key = CASE WHEN excluded.entry_at > entry_at THEN excluded.entry_key ELSE entry_key END,
			entry_at = max(entry_at, excluded.entry_at)
	`, m.ServerID, m.Name, m.JoinedAt, m.RemovedAt, m.ControlAt, m.EntryAddresses, m.EntryKey, m.EntryAt)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateFleetMembers()
	}
	return err
}

// JoinFleet records that a user added a daemon now. It outdates a removal even if the clock that dated it was ahead.
func (s *Store) JoinFleet(serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, joined_at) VALUES (?, ?)
		ON CONFLICT(server_id) DO UPDATE SET joined_at = max(joined_at, excluded.joined_at, removed_at + 1)
	`, serverID, time.Now().UnixMilli())
	if err == nil && s.cache != nil {
		s.cache.invalidateFleetMembers()
	}
	return err
}

// SetFleetControl makes a daemon the control computer from now on. It outdates the last choice even if the clock that dated it was ahead.
func (s *Store) SetFleetControl(serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, control_at) SELECT ?, max(?, 1 + (SELECT coalesce(max(control_at), 0) FROM fleet_members))
		WHERE true
		ON CONFLICT(server_id) DO UPDATE SET control_at = excluded.control_at
	`, serverID, time.Now().UnixMilli())
	if err == nil && s.cache != nil {
		s.cache.invalidateFleetMembers()
	}
	return err
}

// LeaveFleet records that a user removed a daemon now, whatever clock dated its joining.
func (s *Store) LeaveFleet(serverID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO fleet_members(server_id, removed_at) VALUES (?, ?)
		ON CONFLICT(server_id) DO UPDATE SET removed_at = max(removed_at, excluded.removed_at, joined_at)
	`, serverID, time.Now().UnixMilli())
	if err == nil && s.cache != nil {
		s.cache.invalidateFleetMembers()
	}
	return err
}
