//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const promptUsesSchema = `
CREATE TABLE IF NOT EXISTS prompt_uses (
	id TEXT PRIMARY KEY,
	prompt TEXT NOT NULL,
	session_id TEXT NOT NULL,
	at INTEGER NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS prompt_uses_prompt ON prompt_uses(prompt, at DESC);
CREATE INDEX IF NOT EXISTS prompt_uses_session ON prompt_uses(session_id);
`

// KeepPromptUse adds u to the history of its prompt, which holds the newest protocol.PromptUsesKept.
func (s *Store) KeepPromptUse(u protocol.PromptUse) error {
	u.ID, u.At, u.SessionTitle = uuid.NewString(), time.Now().UTC(), ""
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO prompt_uses(id, prompt, session_id, at, data) VALUES (?, ?, ?, ?, ?)`, u.ID, u.Prompt, u.SessionID, u.At.UnixNano(), string(raw)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM prompt_uses WHERE id IN (SELECT id FROM prompt_uses WHERE prompt = ? ORDER BY at DESC, rowid DESC LIMIT -1 OFFSET ?)`, u.Prompt, protocol.PromptUsesKept); err != nil {
		return err
	}
	return tx.Commit()
}

// PromptUses returns the kept uses of the prompt name, the newest first.
func (s *Store) PromptUses(name string) ([]protocol.PromptUse, error) {
	rows, err := s.roDB().Query(`SELECT data FROM prompt_uses WHERE prompt = ? ORDER BY at DESC, rowid DESC`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.PromptUse{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var u protocol.PromptUse
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ForgetPromptUses removes the use id of the prompt name, or all of its uses when id is empty.
func (s *Store) ForgetPromptUses(name, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM prompt_uses WHERE prompt = ? AND (? = '' OR id = ?)`, name, id, id)
	return err
}
