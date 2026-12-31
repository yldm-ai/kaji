//go:build !js

package store

import (
	"database/sql"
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
	data TEXT NOT NULL,
	scope TEXT NOT NULL DEFAULT '',
	repository TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS prompt_uses_prompt ON prompt_uses(prompt, at DESC);
CREATE INDEX IF NOT EXISTS prompt_uses_session ON prompt_uses(session_id);
`

// migratePromptUses adds the columns that tell prompts of one name apart. The uses kept before have neither.
func (s *Store) migratePromptUses() error {
	if _, err := s.db.Exec(promptUsesSchema); err != nil {
		return err
	}
	for _, col := range []string{"scope", "repository"} {
		var has bool
		if err := s.db.QueryRow(`SELECT count(*) > 0 FROM pragma_table_info('prompt_uses') WHERE name = ?`, col).Scan(&has); err != nil {
			return err
		}
		if !has {
			if _, err := s.db.Exec(`ALTER TABLE prompt_uses ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	return nil
}

// KeepPromptUse adds u to the history of its prompt, that of u.Scope and u.Repository, which holds the newest protocol.PromptUsesKept.
func (s *Store) KeepPromptUse(u protocol.PromptUse) error {
	u.ID, u.At, u.SessionTitle = uuid.NewString(), time.Now().UTC(), ""
	pb, raw, err := encodePooledJSON(&u)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO prompt_uses(id, prompt, session_id, at, data, scope, repository) VALUES (?, ?, ?, ?, ?, ?, ?)`, u.ID, u.Prompt, u.SessionID, u.At.UnixNano(), bytesToString(raw), string(u.Scope), u.Repository); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM prompt_uses WHERE id IN (SELECT id FROM prompt_uses WHERE prompt = ? AND scope = ? AND repository = ? ORDER BY at DESC, rowid DESC LIMIT -1 OFFSET ?)`, u.Prompt, string(u.Scope), u.Repository, protocol.PromptUsesKept); err != nil {
		return err
	}
	return tx.Commit()
}

// PromptUses returns the kept uses of the prompt name of scope and repository, the newest first, and with them those that were kept without a scope. An empty scope returns the uses of every prompt of that name.
func (s *Store) PromptUses(name string, scope protocol.PromptScope, repository string) ([]protocol.PromptUse, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listPromptUses != nil {
		rows, err = s.stmts.listPromptUses.Query(name, string(scope), repository)
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM prompt_uses WHERE prompt = ?1 AND (?2 = '' OR scope = '' OR (scope = ?2 AND repository = ?3)) ORDER BY at DESC, rowid DESC`, name, string(scope), repository)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.PromptUse{}
	var id string
	var raw []byte
	scanArgs := []any{&id, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, err
		}
		var u protocol.PromptUse
		if err := unmarshalStoreJSON(raw, &u); err != nil {
			s.tellUnreadable("prompt_uses", id, err)
			continue
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ForgetPromptUses removes the use id of the prompt name, or when id is empty all uses of every prompt of that name.
func (s *Store) ForgetPromptUses(name, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM prompt_uses WHERE prompt = ? AND (? = '' OR id = ?)`, name, id, id)
	return err
}

// ForgetDaemonPromptUses removes the uses of the daemon's prompt name, and those that were kept without a scope. The history of a repository's prompt of that name stays.
func (s *Store) ForgetDaemonPromptUses(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM prompt_uses WHERE prompt = ? AND scope != ?`, name, string(protocol.PromptScopeRepo))
	return err
}
