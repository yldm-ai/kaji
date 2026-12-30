//go:build !js

package store

import (
	"database/sql"
	"errors"
)

const automationDaysSchema = `
CREATE TABLE IF NOT EXISTS automation_days (
	day TEXT PRIMARY KEY,
	data TEXT NOT NULL
) WITHOUT ROWID;
`

// automationDaysKept is how many days stay besides the current one.
const automationDaysKept = 60

func (s *Store) migrateAutomationDays() error {
	_, err := s.db.Exec(automationDaysSchema)
	return err
}

// AutomationDay reads what the automations spent on a day (2006-01-02) into out, which stays as it is when nothing was saved for it.
func (s *Store) AutomationDay(day string, out any) error {
	var data []byte
	err := s.roDB().QueryRow("SELECT data FROM automation_days WHERE day=?", day).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return unmarshalStoreJSONLegacy(data, out)
}

// SaveAutomationDay replaces what the automations spent on a day and forgets the days long before it.
func (s *Store) SaveAutomationDay(day string, v any) error {
	pb, data, err := encodePooledJSON(v)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec("INSERT INTO automation_days(day,data) VALUES(?,?) ON CONFLICT(day) DO UPDATE SET data=excluded.data", day, bytesToString(data)); err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM automation_days WHERE day NOT IN (SELECT day FROM automation_days ORDER BY day DESC LIMIT ?)", automationDaysKept+1)
	return err
}
