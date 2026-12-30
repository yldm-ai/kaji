//go:build !js

package store

import (
	"strconv"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// swarmEventsKept bounds the swarm log over all swarms; the oldest entries go first.
	swarmEventsKept = 5000
	// swarmEventsPage and swarmEventsMaxPage are how many entries one read returns.
	swarmEventsPage    = 100
	swarmEventsMaxPage = 1000
)

// AddSwarmEvent appends to the swarm log, which outlives the swarms.
func (s *Store) AddSwarmEvent(ev protocol.SwarmEvent) error {
	ev.ID = 0 // the row has it
	pb, b, err := encodePooledJSON(&ev)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`INSERT INTO swarm_events(swarm_id, caller_session_id, data) VALUES (?, ?, ?)`, ev.SwarmID, ev.CallerSessionID, bytesToString(b))
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM swarm_events WHERE id <= ?`, id-swarmEventsKept)
	return err
}

// ListSwarmEvents returns the matching entries of the swarm log, newest first.
func (s *Store) ListSwarmEvents(req protocol.SwarmEventsRequest) ([]protocol.SwarmEvent, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = swarmEventsPage
	}
	rows, err := s.roDB().Query(`
		SELECT id, data FROM swarm_events
		WHERE (?1 = '' OR swarm_id = ?1) AND (?2 = '' OR caller_session_id = ?2) AND (?3 = 0 OR id < ?3)
		ORDER BY id DESC LIMIT ?4
	`, req.SwarmID, req.CallerSessionID, max(req.Before, 0), min(limit, swarmEventsMaxPage))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.SwarmEvent{}
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var ev protocol.SwarmEvent
		if err := unmarshalStoreJSON(raw, &ev); err != nil {
			s.tellUnreadable("swarm_events", strconv.FormatInt(id, 10), err)
			continue
		}
		ev.ID = id
		out = append(out, ev)
	}
	return out, rows.Err()
}
