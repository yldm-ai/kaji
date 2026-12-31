//go:build !js

package store

import (
	"database/sql"
	"errors"
	"log"
	"strconv"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// UnreadableRow is a project, workspace or session whose record does not parse. The lists leave it out and the database keeps it as it is. Its columns still say what it belongs to, so that cleanup does not take it for one that does not exist.
type UnreadableRow struct {
	ID string
	// ParentID is the project of a workspace or the workspace of a session.
	ParentID string
	// Cwd is the directory of the project, workspace or session.
	Cwd string
}

// tellUnreadable logs a row that a list leaves out. The lists are read all the time; once per row is enough.
func (s *Store) tellUnreadable(table, id string, err error) {
	if _, told := s.toldUnreadable.LoadOrStore(table+"/"+id, true); !told {
		log.Printf("store: left out %s %s, whose record cannot be read: %v", table, id, err)
	}
}

// damagedItem stands in for the item of a timeline row that cannot be read. A page that left the row out could be empty and still not be the last one.
func (s *Store) damagedItem(table, sessionID string, seq int64, err error) protocol.TimelineItem {
	s.tellUnreadable(table, sessionID+"/"+strconv.FormatInt(seq, 10), err)
	return protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "warning", Text: "This entry is damaged and cannot be read."}
}

// scanRecords reads rows of id, parent, directory and JSON record from table, setting aside those whose record does not parse.
func scanRecords[T any](s *Store, table string, rows *sql.Rows) ([]T, []UnreadableRow, error) {
	defer rows.Close()
	bp := getStoreJSONDecScratch()
	defer putStoreJSONDecScratch(bp)
	var out []T
	var unreadable []UnreadableRow
	var row UnreadableRow
	var raw string
	scanArgs := []any{&row.ID, &row.ParentID, &row.Cwd, &raw}
	for rows.Next() {
		if err := rows.Scan(scanArgs...); err != nil {
			return nil, nil, err
		}
		if out == nil {
			out = make([]T, 0, 16)
		}
		var zero T
		out = append(out, zero)
		if err := unmarshalStoreJSONStringWith(bp, raw, &out[len(out)-1]); err != nil {
			out = out[:len(out)-1]
			s.tellUnreadable(table, row.ID, err)
			unreadable = append(unreadable, row)
			continue
		}
	}
	return out, unreadable, rows.Err()
}

// WorkspaceProject is the project of workspace id, read from its column: the way to it when GetWorkspace cannot read the record.
func (s *Store) WorkspaceProject(id string) (string, error) {
	var project string
	err := s.roDB().QueryRow(`SELECT project_id FROM workspaces WHERE id = ?`, id).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return project, err
}
