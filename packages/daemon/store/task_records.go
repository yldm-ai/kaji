//go:build !js

package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The task ledger (protocol.TaskRecord): the daemon's own records and the copies of those of its connected hosts, told apart by server_id. Nothing deletes rows, because the ledger is what is left of a task once its session or its host is gone. rev orders the changes of one daemon's records; a copy keeps the rev of its original, so the highest one is where the next sync goes on.
const taskRecordsSchema = `
CREATE TABLE IF NOT EXISTS task_records (
	server_id TEXT NOT NULL,
	id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	rev INTEGER NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY (server_id, id)
);
CREATE INDEX IF NOT EXISTS idx_task_records_rev ON task_records(server_id, rev);
CREATE INDEX IF NOT EXISTS idx_task_records_session ON task_records(session_id);
`

var taskAcceptanceKey = []byte(`"acceptance"`)

func (s *Store) migrateTaskRecords() error {
	_, err := s.db.Exec(taskRecordsSchema)
	return err
}

// SaveTaskRecord inserts or replaces a record of the daemon r.ServerID, which is this one. The revision is at least the time, so that it also grows past those that were given out before an older copy of the database was restored.
func (s *Store) SaveTaskRecord(r protocol.TaskRecord) error {
	pb, b, err := encodePooledJSON(&r)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMicro := time.Now().UnixMicro()
	if s.stmts != nil && s.stmts.saveTaskRecord != nil {
		_, err = s.stmts.saveTaskRecord.Exec(r.ServerID, r.ID, r.SessionID, nowMicro, bytesToString(b))
	} else {
		_, err = s.db.Exec(`
			INSERT INTO task_records(server_id, id, session_id, rev, data)
			VALUES (?1, ?2, ?3, max(?4, (SELECT coalesce(max(rev), 0) + 1 FROM task_records WHERE server_id = ?1)), ?5)
			ON CONFLICT(server_id, id) DO UPDATE SET session_id=excluded.session_id, rev=excluded.rev, data=excluded.data
		`, r.ServerID, r.ID, r.SessionID, nowMicro, bytesToString(b))
	}
	return err
}

// CopyTaskRecords stores a page of the records of another daemon, which ends at revision rev. An acceptance check that was recorded here is kept while the other daemon does not have a newer one.
func (s *Store) CopyTaskRecords(serverID string, records []protocol.TaskRecord, revs []int64) error {
	if len(records) != len(revs) {
		return errors.New("every task record needs a revision")
	}
	if len(records) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	selStmt, err := tx.Prepare(`SELECT data FROM task_records WHERE server_id = ? AND id = ?`)
	if err != nil {
		return err
	}
	defer selStmt.Close()
	insStmt, err := tx.Prepare(`INSERT OR REPLACE INTO task_records(server_id, id, session_id, rev, data) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insStmt.Close()
	var raw []byte
	for i, r := range records {
		r.ServerID = serverID
		raw = raw[:0]
		switch err := selStmt.QueryRow(serverID, r.ID).Scan(&raw); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			if bytes.Contains(raw, taskAcceptanceKey) {
				var last struct {
					Acceptance *protocol.TaskAcceptance `json:"acceptance,omitempty"`
				}
				if json.Unmarshal(raw, &last) == nil && last.Acceptance != nil && (r.Acceptance == nil || r.Acceptance.At.Before(last.Acceptance.At)) {
					r.Acceptance = last.Acceptance
				}
			}
		}
		pb, b, err := encodePooledJSON(&r)
		if err != nil {
			return err
		}
		_, execErr := insStmt.Exec(serverID, r.ID, r.SessionID, revs[i], bytesToString(b))
		putPooledJSON(pb)
		if execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

// ReplaceTaskCopy changes the copy of a record without a new revision, so that the next sync goes on where the last one ended.
func (s *Store) ReplaceTaskCopy(r protocol.TaskRecord) error {
	pb, b, err := encodePooledJSON(&r)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stmts != nil && s.stmts.replaceTaskCopy != nil {
		_, err = s.stmts.replaceTaskCopy.Exec(bytesToString(b), r.ServerID, r.ID)
	} else {
		_, err = s.db.Exec(`UPDATE task_records SET data = ? WHERE server_id = ? AND id = ?`, bytesToString(b), r.ServerID, r.ID)
	}
	return err
}

// TaskRevision is the highest revision stored for a daemon, 0 without records.
func (s *Store) TaskRevision(serverID string) (rev int64, err error) {
	if s.stmts != nil && s.stmts.taskRevision != nil {
		err = s.stmts.taskRevision.QueryRow(serverID).Scan(&rev)
	} else {
		err = s.roDB().QueryRow(`SELECT coalesce(max(rev), 0) FROM task_records WHERE server_id = ?`, serverID).Scan(&rev)
	}
	return rev, err
}

// TaskRecordsAfter returns up to limit records of a daemon that changed after rev, in the order they changed, each with its revision.
func (s *Store) TaskRecordsAfter(serverID string, rev int64, limit int) ([]protocol.TaskRecord, []int64, error) {
	if s.stmts != nil && s.stmts.taskRecordsAfter != nil {
		rows, err := s.stmts.taskRecordsAfter.Query(serverID, rev, limit)
		if err != nil {
			return nil, nil, err
		}
		return scanTaskRecords(rows, min(limit, 64))
	}
	return s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND rev > ? ORDER BY rev LIMIT ?`, serverID, rev, limit)
}

// TaskRecords returns the records of all daemons.
func (s *Store) TaskRecords() ([]protocol.TaskRecord, error) {
	if s.stmts != nil && s.stmts.taskRecordsAll != nil {
		rows, err := s.stmts.taskRecordsAll.Query()
		if err != nil {
			return nil, err
		}
		out, _, err := scanTaskRecords(rows, 32)
		return out, err
	}
	out, _, err := s.queryTaskRecords(`SELECT data, rev FROM task_records`)
	return out, err
}

// OwnTaskRecords returns the records of one daemon.
func (s *Store) OwnTaskRecords(serverID string) ([]protocol.TaskRecord, error) {
	if s.stmts != nil && s.stmts.ownTaskRecords != nil {
		rows, err := s.stmts.ownTaskRecords.Query(serverID)
		if err != nil {
			return nil, err
		}
		out, _, err := scanTaskRecords(rows, 32)
		return out, err
	}
	out, _, err := s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ?`, serverID)
	return out, err
}

// TaskRecord returns the record of a daemon by its ID.
func (s *Store) TaskRecord(serverID, id string) (protocol.TaskRecord, bool, error) {
	if s.stmts != nil && s.stmts.taskRecordByID != nil {
		rows, err := s.stmts.taskRecordByID.Query(serverID, id)
		if err != nil {
			return protocol.TaskRecord{}, false, err
		}
		return first(scanTaskRecords(rows, 1))
	}
	return first(s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND id = ?`, serverID, id))
}

// TaskRecordOfSession returns the record a session of a daemon works on.
func (s *Store) TaskRecordOfSession(serverID, sessionID string) (protocol.TaskRecord, bool, error) {
	if s.stmts != nil && s.stmts.taskRecordOfSession != nil {
		rows, err := s.stmts.taskRecordOfSession.Query(serverID, sessionID)
		if err != nil {
			return protocol.TaskRecord{}, false, err
		}
		return first(scanTaskRecords(rows, 1))
	}
	return first(s.queryTaskRecords(`SELECT data, rev FROM task_records WHERE server_id = ? AND session_id = ? ORDER BY rev DESC LIMIT 1`, serverID, sessionID))
}

func first(records []protocol.TaskRecord, _ []int64, err error) (protocol.TaskRecord, bool, error) {
	if err != nil || len(records) == 0 {
		return protocol.TaskRecord{}, false, err
	}
	return records[0], true, nil
}

func (s *Store) queryTaskRecords(query string, args ...any) ([]protocol.TaskRecord, []int64, error) {
	rows, err := s.roDB().Query(query, args...)
	if err != nil {
		return nil, nil, err
	}
	return scanTaskRecords(rows, 8)
}

func scanTaskRecords(rows *sql.Rows, capHint int) ([]protocol.TaskRecord, []int64, error) {
	defer func() { _ = rows.Close() }()
	out := make([]protocol.TaskRecord, 0, capHint)
	revs := make([]int64, 0, capHint)
	var raw []byte
	var rev int64
	scanArgs := []any{&raw, &rev}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		var r protocol.TaskRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, nil, err
		}
		out, revs = append(out, r), append(revs, rev)
	}
	return out, revs, rows.Err()
}
