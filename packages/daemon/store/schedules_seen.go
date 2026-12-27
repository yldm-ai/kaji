//go:build !js

package store

import (
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// schedulesSeenKey is the store_meta row with the last time a daemon watched over the schedules, in Unix seconds.
const schedulesSeenKey = "schedules_seen_at"

// SchedulesSeen returns the last time a daemon watched over the schedules; what was due later was missed. It is zero for data of a daemon that did not write it down.
func (s *Store) SchedulesSeen() (time.Time, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT value FROM store_meta WHERE key = ?`, schedulesSeenKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(sec, 0).UTC(), nil
}

// MarkSchedulesSeen records that a daemon watched over the schedules until at.
func (s *Store) MarkSchedulesSeen(at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO store_meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, schedulesSeenKey, strconv.FormatInt(at.Unix(), 10))
	return err
}
