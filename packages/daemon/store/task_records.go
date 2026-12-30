//go:build !js

package store

import (
	"database/sql"
	"errors"
	"strings"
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
CREATE INDEX IF NOT EXISTS idx_task_records_server_session ON task_records(server_id, session_id, rev DESC);
`

const taskAcceptanceNeedle = `"acceptance"`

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
	var rev int64
	if s.stmts != nil && s.stmts.saveTaskRecord != nil {
		err = s.stmts.saveTaskRecord.QueryRow(r.ServerID, r.ID, r.SessionID, nowMicro, bytesToString(b)).Scan(&rev)
	} else {
		err = s.db.QueryRow(`
			INSERT INTO task_records(server_id, id, session_id, rev, data)
			VALUES (?1, ?2, ?3, max(?4, (SELECT coalesce(max(rev), 0) + 1 FROM task_records WHERE server_id = ?1)), ?5)
			ON CONFLICT(server_id, id) DO UPDATE SET session_id=excluded.session_id, rev=excluded.rev, data=excluded.data
			RETURNING rev
		`, r.ServerID, r.ID, r.SessionID, nowMicro, bytesToString(b)).Scan(&rev)
	}
	if err == nil && s.cache != nil {
		s.cache.upsertTaskRecord(r.ServerID, r, rev)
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
	const batchN = 64

	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		useDirectTx   = s.canUseDirectWriteTx() && s.stmts.upsertTaskCopy != nil
		tx            *sql.Tx
		directCommit  bool
		err           error
		selOneStmt    *sql.Stmt
		selBatchStmt  *sql.Stmt
		insOneStmt    *sql.Stmt
		insBatchStmt  *sql.Stmt
		closeOnReturn []*sql.Stmt
	)
	if useDirectTx {
		if _, err = s.stmts.beginTx.Exec(); err != nil {
			return err
		}
		defer func() {
			if !directCommit {
				_, _ = s.stmts.rollbackTx.Exec()
			}
		}()
		selOneStmt = s.stmts.selectTaskData
		selBatchStmt = s.stmts.selectTaskAcceptBatch64
		insOneStmt = s.stmts.upsertTaskCopy
		if len(records) >= batchN {
			insBatchStmt = s.stmts.upsertTaskCopyBatch64
		}
	} else {
		tx, err = s.db.Begin()
		if err != nil {
			return err
		}
		defer func() {
			for _, st := range closeOnReturn {
				_ = st.Close()
			}
			_ = tx.Rollback()
		}()
		if s.stmts != nil && s.stmts.selectTaskData != nil {
			selOneStmt = tx.Stmt(s.stmts.selectTaskData)
		} else {
			selOneStmt, err = tx.Prepare(`SELECT data FROM task_records WHERE server_id = ? AND id = ?`)
			if err != nil {
				return err
			}
		}
		closeOnReturn = append(closeOnReturn, selOneStmt)
		if s.stmts != nil && s.stmts.selectTaskAcceptBatch64 != nil {
			selBatchStmt = tx.Stmt(s.stmts.selectTaskAcceptBatch64)
			closeOnReturn = append(closeOnReturn, selBatchStmt)
		}
		if s.stmts != nil && s.stmts.upsertTaskCopy != nil {
			insOneStmt = tx.Stmt(s.stmts.upsertTaskCopy)
		} else {
			insOneStmt, err = tx.Prepare(`INSERT OR REPLACE INTO task_records(server_id, id, session_id, rev, data) VALUES (?, ?, ?, ?, ?)`)
			if err != nil {
				return err
			}
		}
		closeOnReturn = append(closeOnReturn, insOneStmt)
		if len(records) >= batchN && s.stmts != nil && s.stmts.upsertTaskCopyBatch64 != nil {
			insBatchStmt = tx.Stmt(s.stmts.upsertTaskCopyBatch64)
			closeOnReturn = append(closeOnReturn, insBatchStmt)
		}
	}

	var existingAccept map[string]*protocol.TaskAcceptance
	var decBP *[]byte
	parseAccept := func(raw string) *protocol.TaskAcceptance {
		if !strings.Contains(raw, taskAcceptanceNeedle) {
			return nil
		}
		if decBP == nil {
			decBP = getStoreJSONDecScratch()
		}
		var last struct {
			Acceptance *protocol.TaskAcceptance `json:"acceptance,omitempty"`
		}
		if unmarshalStoreJSONStringWith(decBP, raw, &last) == nil {
			return last.Acceptance
		}
		return nil
	}
	defer func() {
		if decBP != nil {
			putStoreJSONDecScratch(decBP)
		}
	}()

	if len(records) >= 2 && selBatchStmt != nil {
		var qArgs [batchN + 1]any
		qArgs[0] = serverID
		var id, raw string
		scanArgs := []any{&id, &raw}
		for start := 0; start < len(records); start += batchN {
			end := min(start+batchN, len(records))
			lastID := records[end-1].ID
			for j := 0; j < batchN; j++ {
				if start+j < end {
					qArgs[j+1] = records[start+j].ID
				} else {
					qArgs[j+1] = lastID
				}
			}
			rows, qerr := selBatchStmt.Query(qArgs[:]...)
			if qerr != nil {
				return qerr
			}
			for rows.Next() {
				if serr := rows.Scan(scanArgs...); serr != nil {
					_ = rows.Close()
					return serr
				}
				if acc := parseAccept(raw); acc != nil {
					if existingAccept == nil {
						existingAccept = make(map[string]*protocol.TaskAcceptance, 8)
					}
					existingAccept[id] = acc
				}
			}
			rerr := rows.Err()
			_ = rows.Close()
			if rerr != nil {
				return rerr
			}
		}
	} else {
		var raw string
		for i := range records {
			switch qerr := selOneStmt.QueryRow(serverID, records[i].ID).Scan(&raw); {
			case errors.Is(qerr, sql.ErrNoRows):
			case qerr != nil:
				return qerr
			default:
				if acc := parseAccept(raw); acc != nil {
					if existingAccept == nil {
						existingAccept = make(map[string]*protocol.TaskAcceptance, 4)
					}
					existingAccept[records[i].ID] = acc
				}
			}
		}
	}

	type encodedSpan struct {
		off, end int
	}
	var spansStack [256]encodedSpan
	var spans []encodedSpan
	if len(records) <= len(spansStack) {
		spans = spansStack[:len(records)]
	} else {
		spans = make([]encodedSpan, len(records))
	}
	pb := getPooledJSONBuf()
	if wantCap := len(records) * 256; pb.buf.Cap() < wantCap {
		pb.buf.Grow(wantCap)
	}
	defer putPooledJSON(pb)

	var finalRecs []protocol.TaskRecord
	if s.cache != nil {
		finalRecs = make([]protocol.TaskRecord, len(records))
	}
	for i := range records {
		r := records[i]
		r.ServerID = serverID
		if existingAccept != nil {
			if last := existingAccept[r.ID]; last != nil && (r.Acceptance == nil || r.Acceptance.At.Before(last.At)) {
				r.Acceptance = last
			}
		}
		if r.Acceptance != nil {
			if existingAccept == nil {
				existingAccept = make(map[string]*protocol.TaskAcceptance, 4)
			}
			existingAccept[r.ID] = r.Acceptance
		}
		if finalRecs != nil {
			finalRecs[i] = r
		}
		off, end, encErr := pb.encode(&r)
		if encErr != nil {
			return encErr
		}
		spans[i] = encodedSpan{off: off, end: end}
	}
	arenaStr := bytesToString(pb.buf.Bytes())

	i := 0
	if insBatchStmt != nil {
		var insArgs [batchN * 5]any
		for ; i+batchN <= len(records); i += batchN {
			off := 0
			for j := 0; j < batchN; j++ {
				idx := i + j
				sp := spans[idx]
				insArgs[off] = serverID
				insArgs[off+1] = records[idx].ID
				insArgs[off+2] = records[idx].SessionID
				insArgs[off+3] = revs[idx]
				insArgs[off+4] = arenaStr[sp.off:sp.end]
				off += 5
			}
			if _, err := insBatchStmt.Exec(insArgs[:]...); err != nil {
				return err
			}
		}
	}
	for ; i < len(records); i++ {
		sp := spans[i]
		if _, err := insOneStmt.Exec(serverID, records[i].ID, records[i].SessionID, revs[i], arenaStr[sp.off:sp.end]); err != nil {
			return err
		}
	}

	if useDirectTx {
		if _, err := s.stmts.commitTx.Exec(); err != nil {
			return err
		}
		directCommit = true
		if s.cache != nil {
			s.cache.upsertTaskRecords(serverID, finalRecs, revs)
		}
		return nil
	}
	for _, st := range closeOnReturn {
		_ = st.Close()
	}
	closeOnReturn = nil
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.upsertTaskRecords(serverID, finalRecs, revs)
	}
	return nil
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
	if err == nil && s.cache != nil {
		s.cache.replaceTaskRecordCopy(r.ServerID, r)
	}
	return err
}

// TaskRevision is the highest revision stored for a daemon, 0 without records.
func (s *Store) TaskRevision(serverID string) (rev int64, err error) {
	if s.cache != nil {
		if cached, hit := s.cache.getTaskRevision(serverID); hit {
			return cached, nil
		}
	}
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
	var cacheGen uint64
	if s.cache != nil {
		if out, hit, gen := s.cache.getAllTaskRecords(); hit {
			return out, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		out  []protocol.TaskRecord
		revs []int64
		err  error
	)
	if s.stmts != nil && s.stmts.taskRecordsAll != nil {
		rows, qerr := s.stmts.taskRecordsAll.Query()
		if qerr != nil {
			return nil, qerr
		}
		out, revs, err = scanTaskRecords(rows, 32)
	} else {
		out, revs, err = s.queryTaskRecords(`SELECT data, rev FROM task_records`)
	}
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setAllTaskRecords(cacheGen, out, revs)
	}
	return out, nil
}

// OwnTaskRecords returns the records of one daemon.
func (s *Store) OwnTaskRecords(serverID string) ([]protocol.TaskRecord, error) {
	if s.cache != nil {
		if out, hit := s.cache.getOwnTaskRecords(serverID); hit {
			return out, nil
		}
	}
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
	if s.cache != nil {
		if rec, ok, hit := s.cache.getTaskRecord(serverID, id); hit {
			return rec, ok, nil
		}
	}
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
	if s.cache != nil {
		if rec, ok, hit := s.cache.getTaskRecordOfSession(serverID, sessionID); hit {
			return rec, ok, nil
		}
	}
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
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	out := make([]protocol.TaskRecord, 0, capHint)
	revs := make([]int64, 0, capHint)
	var raw string
	var rev int64
	scanArgs := []any{&raw, &rev}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		out = append(out, protocol.TaskRecord{})
		if err := unmarshalStoreJSONStringWith(bp, raw, &out[len(out)-1]); err != nil {
			return nil, nil, err
		}
		revs = append(revs, rev)
	}
	return out, revs, rows.Err()
}
