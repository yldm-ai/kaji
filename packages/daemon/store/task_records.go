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

const (
	taskAcceptanceNeedle = `"acceptance"`
	taskEditedAtNeedle   = `"editedAt"`
)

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

// keepTaskEdits has r, which comes from its own daemon, keep what somebody last did to the copy here at the time at: what they checked, what they wrote, and where they put the task.
func keepTaskEdits(r *protocol.TaskRecord, acceptance *protocol.TaskAcceptance, last *protocol.TaskCard, at time.Time) {
	newer := r.EditedAt().Before(at)
	if acceptance != nil && (r.Acceptance == nil || r.Acceptance.At.Before(acceptance.At)) {
		r.Acceptance = acceptance
	}
	if last == nil {
		return
	}
	words, place := r.Card, r.Card
	if last.EditedAt != nil && (r.Card == nil || r.Card.EditedAt == nil || r.Card.EditedAt.Before(*last.EditedAt)) {
		words = last
	}
	// What a session did to the task since then moves it, except out of Done, where only a person takes it from. Where the card went here after the edit, nobody put it, so the other daemon knows better.
	if newer && (r.Card == nil || last.Column == protocol.TaskColumnDone || !r.Card.MovedAt.After(at) && !last.MovedAt.After(at)) {
		place = last
	}
	if r.Card == nil {
		words = last
	} else if words == r.Card && place == r.Card {
		return
	}
	c := *words
	c.Column, c.Order, c.MovedAt = place.Column, place.Order, place.MovedAt
	if r.Card != nil {
		c.Evidence = protocol.MergeTaskEvidence(r.Card.Evidence, last.Evidence)
		for _, rejected := range []time.Time{r.Card.RejectedAt, last.RejectedAt} {
			if rejected.After(c.RejectedAt) {
				c.RejectedAt = rejected
			}
		}
	}
	r.Card = &c
	if c.Title != "" {
		r.Title = c.Title
	}
}

// CopyTaskRecords stores a page of the records of another daemon, which ends at revision rev. What somebody wrote, moved or checked here is kept while the other daemon does not have anything newer.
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

	type existingEdits struct {
		acceptance *protocol.TaskAcceptance
		card       *protocol.TaskCard
		at         time.Time
	}
	var existing map[string]existingEdits
	var decBP *[]byte
	parseExisting := func(raw string) (existingEdits, bool) {
		hasAcc := strings.Contains(raw, taskAcceptanceNeedle)
		hasEdit := strings.Contains(raw, taskEditedAtNeedle)
		if !hasAcc && !hasEdit {
			return existingEdits{}, false
		}
		if decBP == nil {
			decBP = getStoreJSONDecScratch()
		}
		var last struct {
			Acceptance *protocol.TaskAcceptance `json:"acceptance,omitempty"`
			Card       *protocol.TaskCard       `json:"card,omitempty"`
		}
		if unmarshalStoreJSONStringWith(decBP, raw, &last) != nil {
			return existingEdits{}, false
		}
		out := existingEdits{acceptance: last.Acceptance, card: last.Card, at: (&protocol.TaskRecord{Acceptance: last.Acceptance, Card: last.Card}).EditedAt()}
		return out, !out.at.IsZero()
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
				if ed, ok := parseExisting(raw); ok {
					if existing == nil {
						existing = make(map[string]existingEdits, 8)
					}
					existing[id] = ed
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
				if ed, ok := parseExisting(raw); ok {
					if existing == nil {
						existing = make(map[string]existingEdits, 4)
					}
					existing[records[i].ID] = ed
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
		if existing != nil {
			if ed, ok := existing[r.ID]; ok {
				keepTaskEdits(&r, ed.acceptance, ed.card, ed.at)
			}
		}
		if at := r.EditedAt(); !at.IsZero() {
			if existing == nil {
				existing = make(map[string]existingEdits, 4)
			}
			existing[r.ID] = existingEdits{acceptance: r.Acceptance, card: r.Card, at: at}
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

// TaskRecordsAfter returns up to limit records of a daemon that changed after rev, in the order they changed, each with its revision. Fewer than limit are the last ones. It leaves out those that cannot be read.
func (s *Store) TaskRecordsAfter(serverID string, rev int64, limit int) (records []protocol.TaskRecord, revs []int64, err error) {
	for {
		var rows *sql.Rows
		want := limit - len(records)
		if s.stmts != nil && s.stmts.taskRecordsAfter != nil {
			rows, err = s.stmts.taskRecordsAfter.Query(serverID, rev, want)
		} else {
			rows, err = s.roDB().Query(`SELECT data, rev, id FROM task_records WHERE server_id = ? AND rev > ? ORDER BY rev LIMIT ?`, serverID, rev, want)
		}
		if err != nil {
			return nil, nil, err
		}
		page, err := s.listTaskRecords(rows, min(want, 64))
		if err != nil {
			return nil, nil, err
		}
		records, revs = append(records, page.records...), append(revs, page.revs...)
		if page.leftOut == 0 || len(page.records)+page.leftOut < want {
			return records, revs, nil
		}
		rev = page.last
	}
}

// TaskRecords returns the records of all daemons, without those that cannot be read.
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
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.taskRecordsAll != nil {
		rows, err = s.stmts.taskRecordsAll.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT data, rev, id FROM task_records`)
	}
	if err != nil {
		return nil, err
	}
	list, err := s.listTaskRecords(rows, 32)
	if err != nil {
		return nil, err
	}
	// The cache also answers for single records, and must not say of one that cannot be read that there is none.
	if s.cache != nil && list.leftOut == 0 {
		s.cache.setAllTaskRecords(cacheGen, list.records, list.revs)
	}
	return list.records, nil
}

// OwnTaskRecords returns the records of one daemon, without those that cannot be read.
func (s *Store) OwnTaskRecords(serverID string) ([]protocol.TaskRecord, error) {
	if s.cache != nil {
		if out, hit := s.cache.getOwnTaskRecords(serverID); hit {
			return out, nil
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.ownTaskRecords != nil {
		rows, err = s.stmts.ownTaskRecords.Query(serverID)
	} else {
		rows, err = s.roDB().Query(`SELECT data, rev, id FROM task_records WHERE server_id = ?`, serverID)
	}
	if err != nil {
		return nil, err
	}
	list, err := s.listTaskRecords(rows, 32)
	return list.records, err
}

// TaskRecord returns the record of a daemon by its ID.
func (s *Store) TaskRecord(serverID, id string) (protocol.TaskRecord, bool, error) {
	if s.cache != nil {
		if rec, ok, hit := s.cache.getTaskRecord(serverID, id); hit {
			return rec, ok, nil
		}
	}
	if s.stmts != nil && s.stmts.taskRecordByID != nil {
		return oneTaskRecord(s.stmts.taskRecordByID.QueryRow(serverID, id))
	}
	return oneTaskRecord(s.roDB().QueryRow(`SELECT data FROM task_records WHERE server_id = ? AND id = ?`, serverID, id))
}

// TaskRecordOfSession returns the record a session of a daemon works on.
func (s *Store) TaskRecordOfSession(serverID, sessionID string) (protocol.TaskRecord, bool, error) {
	if s.cache != nil {
		if rec, ok, hit := s.cache.getTaskRecordOfSession(serverID, sessionID); hit {
			return rec, ok, nil
		}
	}
	if s.stmts != nil && s.stmts.taskRecordOfSession != nil {
		return oneTaskRecord(s.stmts.taskRecordOfSession.QueryRow(serverID, sessionID))
	}
	return oneTaskRecord(s.roDB().QueryRow(`SELECT data FROM task_records WHERE server_id = ? AND session_id = ? ORDER BY rev DESC LIMIT 1`, serverID, sessionID))
}

// oneTaskRecord reads a single record. One that cannot be read is an error, since a caller that takes it for missing would write a new one over it.
func oneTaskRecord(row *sql.Row) (r protocol.TaskRecord, ok bool, err error) {
	var raw string
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return r, false, err
	}
	if err := unmarshalStoreJSONString(raw, &r); err != nil {
		return protocol.TaskRecord{}, false, err
	}
	return r, true, nil
}

// taskRecordList is what listTaskRecords read: the records with their revisions, how many it left out, and the revision of the last row.
type taskRecordList struct {
	records []protocol.TaskRecord
	revs    []int64
	leftOut int
	last    int64
}

// listTaskRecords reads rows of data, revision and ID, without the records that do not parse, and closes rows.
func (s *Store) listTaskRecords(rows *sql.Rows, capHint int) (list taskRecordList, err error) {
	defer func() { _ = rows.Close() }()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	list.records = make([]protocol.TaskRecord, 0, capHint)
	list.revs = make([]int64, 0, capHint)
	var raw, id string
	scanArgs := []any{&raw, &list.last, &id}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return taskRecordList{}, err
		}
		list.records = append(list.records, protocol.TaskRecord{})
		if err := unmarshalStoreJSONStringWith(bp, raw, &list.records[len(list.records)-1]); err != nil {
			s.tellUnreadable("task_records", id, err)
			list.records = list.records[:len(list.records)-1]
			list.leftOut++
			continue
		}
		list.revs = append(list.revs, list.last)
	}
	return list, rows.Err()
}
