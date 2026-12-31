//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const savedPromptsSchema = `
CREATE TABLE IF NOT EXISTS saved_prompts (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

func (s *Store) migrateSavedPrompts() error {
	if _, err := s.db.Exec(savedPromptsSchema); err != nil {
		return err
	}
	return s.migratePromptUses()
}

// SaveSavedPrompt stores a daemon-scope prompt, replacing the one with the same name and keeping its ID; a new prompt gets an ID, and every save sets UpdatedAt.
func (s *Store) SaveSavedPrompt(p protocol.SavedPrompt) (protocol.SavedPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	var err error
	if s.stmts != nil && s.stmts.getSavedPromptID != nil {
		err = s.stmts.getSavedPromptID.QueryRow(p.Name).Scan(&id)
	} else {
		err = s.db.QueryRow(`SELECT id FROM saved_prompts WHERE name = ?`, p.Name).Scan(&id)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = uuid.NewString()
	case err != nil:
		return p, err
	}
	p.ID = id
	p.Scope = protocol.PromptScopeDaemon
	p.Source = ""
	// Shadowing is resolved on each list, never stored.
	p.Shadows = nil
	p.UpdatedAt = time.Now().UTC()
	pb, raw, err := encodePooledJSON(&p)
	if err != nil {
		return p, err
	}
	defer putPooledJSON(pb)
	if s.stmts != nil && s.stmts.upsertSavedPrompt != nil {
		_, err = s.stmts.upsertSavedPrompt.Exec(p.ID, p.Name, bytesToString(raw), p.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO saved_prompts(id, name, data, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at
		`, p.ID, p.Name, bytesToString(raw), p.UpdatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateSavedPrompts()
	}
	return p, err
}

// HasSavedPrompt reports whether there is a daemon-scope prompt named name, also one whose record does not parse.
func (s *Store) HasSavedPrompt(name string) (bool, error) {
	var has bool
	err := s.roDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM saved_prompts WHERE name = ?)`, name).Scan(&has)
	return has, err
}

// ListSavedPrompts returns the daemon-scope prompts sorted by name, without those whose record does not parse.
func (s *Store) ListSavedPrompts() ([]protocol.SavedPrompt, error) {
	var gen uint64
	if s.cache != nil {
		if list, ok, g := s.cache.getSavedPrompts(); ok {
			return list, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listSavedPrompts != nil {
		rows, err = s.stmts.listSavedPrompts.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT name, data FROM saved_prompts ORDER BY name ASC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	var out []protocol.SavedPrompt
	var name, raw string
	scanArgs := []any{&name, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out = append(out, protocol.SavedPrompt{})
		if err := unmarshalStoreJSONStringWith(bp, raw, &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			s.tellUnreadable("saved_prompts", name, err)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setSavedPrompts(gen, out)
	}
	return out, nil
}

// DeleteSavedPrompt deletes the daemon-scope prompt named name and reports whether there was one.
func (s *Store) DeleteSavedPrompt(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		res sql.Result
		err error
	)
	if s.stmts != nil && s.stmts.deleteSavedPrompt != nil {
		res, err = s.stmts.deleteSavedPrompt.Exec(name)
	} else {
		res, err = s.db.Exec(`DELETE FROM saved_prompts WHERE name = ?`, name)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err == nil && n > 0 && s.cache != nil {
		s.cache.invalidateSavedPrompts()
	}
	return n > 0, err
}
