//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const knowledgeSchema = `
CREATE TABLE IF NOT EXISTS knowledge_entries (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	scope TEXT NOT NULL,
	project_id TEXT NOT NULL DEFAULT '',
	key TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	body TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	version INTEGER NOT NULL DEFAULT 1,
	author_id TEXT NOT NULL DEFAULT '',
	author TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	deleted INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_knowledge_unique_active
	ON knowledge_entries(kind, scope, project_id, key) WHERE deleted = 0;
CREATE INDEX IF NOT EXISTS idx_knowledge_scope_project
	ON knowledge_entries(scope, project_id, kind, updated_at DESC);
`

// KnowledgeConflictError is returned when an optimistic lock check fails on SetKnowledge or DeleteKnowledge.
type KnowledgeConflictError struct {
	ID              string
	Key             string
	ExpectedVersion int
	CurrentVersion  int
	Current         *protocol.KnowledgeEntry
}

func (e *KnowledgeConflictError) Error() string {
	target := e.Key
	if target == "" {
		target = e.ID
	}
	if e.CurrentVersion == 0 {
		return fmt.Sprintf("knowledge conflict on %q: expected version %d, but entry does not exist", target, e.ExpectedVersion)
	}
	return fmt.Sprintf("knowledge conflict on %q: expected version %d, current version is %d", target, e.ExpectedVersion, e.CurrentVersion)
}

func (s *Store) migrateKnowledge() error {
	_, err := s.db.Exec(knowledgeSchema)
	return err
}

// ListKnowledge returns lightweight metadata summaries (excluding body) matching req, newest updated first.
func (s *Store) ListKnowledge(req protocol.KnowledgeListRequest) ([]protocol.KnowledgeSummary, error) {
	var where []string
	var args []any
	if !req.IncludeDeleted {
		where = append(where, "deleted = 0")
	}
	if kind := strings.ToLower(strings.TrimSpace(req.Kind)); kind != "" {
		where = append(where, "kind = ?")
		args = append(args, kind)
	}
	if scope := strings.ToLower(strings.TrimSpace(req.Scope)); scope != "" {
		where = append(where, "scope = ?")
		args = append(args, scope)
	}
	if projectID := strings.TrimSpace(req.ProjectID); projectID != "" {
		if strings.ToLower(strings.TrimSpace(req.Scope)) == protocol.KnowledgeScopeProject {
			where = append(where, "project_id = ?")
			args = append(args, projectID)
		} else {
			// When listing for a project without narrowing scope, return project entries for that project plus host/global entries.
			where = append(where, "(scope != ? OR project_id = ?)")
			args = append(args, protocol.KnowledgeScopeProject, projectID)
		}
	}

	q := `SELECT id, kind, scope, project_id, key, title, summary, tags_json, version, author_id, author, updated_at, deleted FROM knowledge_entries`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY updated_at DESC, id ASC"

	rows, err := s.roDB().Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	wantTag := strings.ToLower(strings.TrimSpace(req.Tag))
	wantQuery := strings.ToLower(strings.TrimSpace(req.Query))
	var out []protocol.KnowledgeSummary
	for rows.Next() {
		var item protocol.KnowledgeSummary
		var tagsRaw string
		var updatedNano int64
		var deletedInt int
		if err := rows.Scan(
			&item.ID, &item.Kind, &item.Scope, &item.ProjectID, &item.Key,
			&item.Title, &item.Summary, &tagsRaw, &item.Version,
			&item.AuthorID, &item.Author, &updatedNano, &deletedInt,
		); err != nil {
			return nil, err
		}
		item.UpdatedAt = time.Unix(0, updatedNano).UTC()
		item.Deleted = deletedInt != 0
		if tagsRaw != "" && tagsRaw != "[]" {
			_ = json.Unmarshal([]byte(tagsRaw), &item.Tags)
		}
		if wantTag != "" && !slices.Contains(item.Tags, wantTag) {
			continue
		}
		if wantQuery != "" && !matchesKnowledgeSummary(item, wantQuery) {
			continue
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func matchesKnowledgeSummary(item protocol.KnowledgeSummary, q string) bool {
	if strings.Contains(strings.ToLower(item.Key), q) ||
		strings.Contains(strings.ToLower(item.Title), q) ||
		strings.Contains(strings.ToLower(item.Summary), q) {
		return true
	}
	for _, t := range item.Tags {
		if strings.Contains(t, q) {
			return true
		}
	}
	return false
}

// GetKnowledge fetches a full knowledge entry including its body by ID or by (Kind, Scope, ProjectID, Key).
func (s *Store) GetKnowledge(req protocol.KnowledgeGetRequest) (protocol.KnowledgeEntry, bool, error) {
	entry, ok, err := queryKnowledgeEntry(s.roDB(), req.ID, req.Kind, req.Scope, req.ProjectID, req.Key, false)
	if err != nil || ok || strings.TrimSpace(req.ID) != "" || strings.TrimSpace(req.Scope) != "" || strings.TrimSpace(req.ProjectID) == "" {
		return entry, ok, err
	}
	// The index of a project's session also names the entries of the host and the global ones by their key.
	for _, scope := range []string{protocol.KnowledgeScopeHost, protocol.KnowledgeScopeGlobal} {
		if entry, ok, err = queryKnowledgeEntry(s.roDB(), "", req.Kind, scope, "", req.Key, false); err != nil || ok {
			break
		}
	}
	return entry, ok, err
}

type knowledgeRowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

func queryKnowledgeEntry(q knowledgeRowQuerier, id, kind, scope, projectID, key string, includeDeleted bool) (protocol.KnowledgeEntry, bool, error) {
	id = strings.TrimSpace(id)
	var row *sql.Row
	if id != "" {
		sqlStmt := `SELECT id, kind, scope, project_id, key, title, summary, body, tags_json, version, author_id, author, created_at, updated_at, deleted FROM knowledge_entries WHERE id = ?`
		if !includeDeleted {
			sqlStmt += ` AND deleted = 0`
		}
		row = q.QueryRow(sqlStmt, id)
	} else {
		kind = strings.ToLower(strings.TrimSpace(kind))
		scope = strings.ToLower(strings.TrimSpace(scope))
		projectID = strings.TrimSpace(projectID)
		key = strings.TrimSpace(key)
		if key == "" {
			return protocol.KnowledgeEntry{}, false, errors.New("knowledge lookup requires id or key")
		}
		var where []string
		var args []any
		where = append(where, "key = ?")
		args = append(args, key)
		if kind != "" {
			where = append(where, "kind = ?")
			args = append(args, kind)
		}
		if scope != "" {
			where = append(where, "scope = ?")
			args = append(args, scope)
		}
		if scope == protocol.KnowledgeScopeProject || projectID != "" {
			where = append(where, "project_id = ?")
			args = append(args, projectID)
		}
		if !includeDeleted {
			where = append(where, "deleted = 0")
		}
		row = q.QueryRow(
			`SELECT id, kind, scope, project_id, key, title, summary, body, tags_json, version, author_id, author, created_at, updated_at, deleted FROM knowledge_entries WHERE `+strings.Join(where, " AND ")+` ORDER BY updated_at DESC LIMIT 1`,
			args...,
		)
	}

	var entry protocol.KnowledgeEntry
	var tagsRaw string
	var createdNano, updatedNano int64
	var deletedInt int
	err := row.Scan(
		&entry.ID, &entry.Kind, &entry.Scope, &entry.ProjectID, &entry.Key,
		&entry.Title, &entry.Summary, &entry.Body, &tagsRaw, &entry.Version,
		&entry.AuthorID, &entry.Author, &createdNano, &updatedNano, &deletedInt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.KnowledgeEntry{}, false, nil
	}
	if err != nil {
		return protocol.KnowledgeEntry{}, false, err
	}
	entry.CreatedAt = time.Unix(0, createdNano).UTC()
	entry.UpdatedAt = time.Unix(0, updatedNano).UTC()
	entry.Deleted = deletedInt != 0
	if tagsRaw != "" && tagsRaw != "[]" {
		_ = json.Unmarshal([]byte(tagsRaw), &entry.Tags)
	}
	return entry, true, nil
}

// SetKnowledge creates or updates a knowledge entry atomically with strict optimistic locking.
// When expectedVersion is nil:
//   - if entry.Version > 0, entry.Version is treated as the expected current version;
//   - if entry.Version == 0, creation is enforced (existing active entry causes a conflict).
func (s *Store) SetKnowledge(entry protocol.KnowledgeEntry, expectedVersion *int) (protocol.KnowledgeEntry, error) {
	entry.Normalize()
	if err := entry.Validate(); err != nil {
		return protocol.KnowledgeEntry{}, err
	}

	wantVersion := 0
	if expectedVersion != nil {
		wantVersion = *expectedVersion
		if wantVersion < 0 {
			return protocol.KnowledgeEntry{}, errors.New("expectedVersion must be >= 0")
		}
	} else if entry.Version > 0 {
		wantVersion = entry.Version
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return protocol.KnowledgeEntry{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		existing protocol.KnowledgeEntry
		found    bool
	)
	if entry.ID != "" {
		existing, found, err = queryKnowledgeEntry(tx, entry.ID, "", "", "", "", true)
	} else {
		existing, found, err = queryKnowledgeEntry(tx, "", entry.Kind, entry.Scope, entry.ProjectID, entry.Key, false)
	}
	if err != nil {
		return protocol.KnowledgeEntry{}, err
	}

	// Check for key collision against another active row.
	byKey, keyFound, err := queryKnowledgeEntry(tx, "", entry.Kind, entry.Scope, entry.ProjectID, entry.Key, false)
	if err != nil {
		return protocol.KnowledgeEntry{}, err
	}

	now := time.Now().UTC()
	if wantVersion == 0 {
		if found && !existing.Deleted {
			cp := existing
			return protocol.KnowledgeEntry{}, &KnowledgeConflictError{
				ID: existing.ID, Key: existing.Key, ExpectedVersion: 0, CurrentVersion: existing.Version, Current: &cp,
			}
		}
		if keyFound {
			cp := byKey
			return protocol.KnowledgeEntry{}, &KnowledgeConflictError{
				ID: byKey.ID, Key: byKey.Key, ExpectedVersion: 0, CurrentVersion: byKey.Version, Current: &cp,
			}
		}
		if entry.ID == "" {
			entry.ID = "know-" + uuid.NewString()[:8]
		}
		if found && existing.Deleted {
			entry.Version = existing.Version + 1
			entry.CreatedAt = now
		} else {
			entry.Version = 1
			entry.CreatedAt = now
		}
		entry.UpdatedAt = now
		entry.Deleted = false
	} else {
		if !found || existing.Deleted {
			curVer := 0
			var curPtr *protocol.KnowledgeEntry
			if found {
				curVer = existing.Version
				cp := existing
				curPtr = &cp
			}
			return protocol.KnowledgeEntry{}, &KnowledgeConflictError{
				ID: entry.ID, Key: entry.Key, ExpectedVersion: wantVersion, CurrentVersion: curVer, Current: curPtr,
			}
		}
		if existing.Version != wantVersion {
			cp := existing
			return protocol.KnowledgeEntry{}, &KnowledgeConflictError{
				ID: existing.ID, Key: existing.Key, ExpectedVersion: wantVersion, CurrentVersion: existing.Version, Current: &cp,
			}
		}
		if keyFound && byKey.ID != existing.ID {
			cp := byKey
			return protocol.KnowledgeEntry{}, &KnowledgeConflictError{
				ID: byKey.ID, Key: byKey.Key, ExpectedVersion: wantVersion, CurrentVersion: byKey.Version, Current: &cp,
			}
		}
		entry.ID = existing.ID
		entry.Version = existing.Version + 1
		entry.CreatedAt = existing.CreatedAt
		entry.UpdatedAt = now
		entry.Deleted = false
	}

	tagsJSON := "[]"
	if len(entry.Tags) > 0 {
		b, err := json.Marshal(entry.Tags)
		if err != nil {
			return protocol.KnowledgeEntry{}, err
		}
		tagsJSON = string(b)
	}

	if _, err := tx.Exec(`
		INSERT INTO knowledge_entries(id, kind, scope, project_id, key, title, summary, body, tags_json, version, author_id, author, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(id) DO UPDATE SET
			kind=excluded.kind,
			scope=excluded.scope,
			project_id=excluded.project_id,
			key=excluded.key,
			title=excluded.title,
			summary=excluded.summary,
			body=excluded.body,
			tags_json=excluded.tags_json,
			version=excluded.version,
			author_id=excluded.author_id,
			author=excluded.author,
			created_at=excluded.created_at,
			updated_at=excluded.updated_at,
			deleted=0
	`, entry.ID, entry.Kind, entry.Scope, entry.ProjectID, entry.Key,
		entry.Title, entry.Summary, entry.Body, tagsJSON, entry.Version,
		entry.AuthorID, entry.Author, entry.CreatedAt.UnixNano(), entry.UpdatedAt.UnixNano()); err != nil {
		return protocol.KnowledgeEntry{}, err
	}

	if err := tx.Commit(); err != nil {
		return protocol.KnowledgeEntry{}, err
	}
	return entry, nil
}

// DeleteKnowledge tombstones an active knowledge entry atomically, enforcing ExpectedVersion when provided.
func (s *Store) DeleteKnowledge(req protocol.KnowledgeDeleteRequest) (int, error) {
	if req.ExpectedVersion != nil && *req.ExpectedVersion < 1 {
		return 0, errors.New("expectedVersion for delete must be >= 1")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, found, err := queryKnowledgeEntry(tx, req.ID, req.Kind, req.Scope, req.ProjectID, req.Key, false)
	if err != nil {
		return 0, err
	}
	if !found {
		if req.ExpectedVersion != nil {
			return 0, &KnowledgeConflictError{
				ID: req.ID, Key: req.Key, ExpectedVersion: *req.ExpectedVersion, CurrentVersion: 0,
			}
		}
		return 0, fmt.Errorf("knowledge entry not found")
	}
	if req.ExpectedVersion != nil && existing.Version != *req.ExpectedVersion {
		cp := existing
		return 0, &KnowledgeConflictError{
			ID: existing.ID, Key: existing.Key, ExpectedVersion: *req.ExpectedVersion, CurrentVersion: existing.Version, Current: &cp,
		}
	}

	nextVersion := existing.Version + 1
	nowNano := time.Now().UTC().UnixNano()
	res, err := tx.Exec(
		`UPDATE knowledge_entries SET deleted = 1, body = '', summary = '', version = ?, updated_at = ? WHERE id = ? AND version = ? AND deleted = 0`,
		nextVersion, nowNano, existing.ID, existing.Version,
	)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		cp := existing
		return 0, &KnowledgeConflictError{
			ID: existing.ID, Key: existing.Key, ExpectedVersion: existing.Version, CurrentVersion: existing.Version, Current: &cp,
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return nextVersion, nil
}
