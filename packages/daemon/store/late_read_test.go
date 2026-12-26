//go:build !js

package store

import (
	"database/sql"
	"database/sql/driver"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"modernc.org/sqlite"
)

// afterRead is what the SQL function after_read runs once, after the statement has read its value and before the reader gets it.
var afterRead func()

var registerAfterRead = sync.OnceValue(func() error {
	return sqlite.RegisterScalarFunction("after_read", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if fn := afterRead; fn != nil {
			afterRead = nil
			fn()
		}
		return args[0], nil
	})
})

// openLateRead opens a store that holds the session "se-1" with one row, project "p-1", workspace "ws-1" and a paired device, all of them read from the database and not from the cache.
func openLateRead(t *testing.T) *Store {
	t.Helper()
	if err := registerAfterRead(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveProject(protocol.Project{ID: "p-1", Name: "old", Path: "/p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: "p-1", Title: "old", Cwd: "/p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Title: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendTimelineRow("se-1", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreatePrincipal(protocol.AccessPrincipal{ID: "pr-1", Name: "phone", CreatedAt: time.Now()}, "credential"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// during makes the next run of *stmt, replaced by query, call write between reading the database and returning.
func during(t *testing.T, st *Store, stmt **sql.Stmt, query string, write func() error) {
	t.Helper()
	slow, err := st.roDB().Prepare(query)
	if err != nil {
		t.Fatal(err)
	}
	fast := *stmt
	*stmt = slow
	afterRead = func() {
		if err := write(); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() {
		if afterRead != nil {
			afterRead = nil
			t.Error("the write did not run during the read")
		}
		*stmt = fast
		_ = slow.Close()
	})
}

func TestReadDuringAppendKeepsTheNextSequenceFree(t *testing.T) {
	st := openLateRead(t)
	two := func() error {
		_, err := st.AppendTimelineRow("se-1", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "two"})
		return err
	}
	during(t, st, &st.stmts.timelineMaxSeq, `SELECT after_read(COALESCE(MAX(seq), 0)) FROM timeline_rows WHERE session_id = ?`, two)
	if _, _, _, err := st.FetchTimeline("se-1", 0, 10, true); err != nil {
		t.Fatal(err)
	}
	row, err := st.AppendTimelineRow("se-1", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "three"})
	if err != nil || row.Sequence != 3 {
		t.Fatalf("append after a concurrent read: seq %d, %v", row.Sequence, err)
	}
}

func TestReadDuringAppendKeepsTheHead(t *testing.T) {
	st := openLateRead(t)
	during(t, st, &st.stmts.timelineHeadSeq, `SELECT after_read(COALESCE(MAX(seq), 0)) FROM timeline_rows WHERE session_id = ? AND retired = 0`, func() error {
		_, err := st.AppendTimelineRow("se-1", 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "two"})
		return err
	})
	if _, err := st.TimelineHeadSeq("se-1"); err != nil {
		t.Fatal(err)
	}
	if head, err := st.TimelineHeadSeq("se-1"); err != nil || head != 2 {
		t.Fatalf("head after a concurrent append: %d, %v", head, err)
	}
}

func TestReadDuringRewindKeepsTheHead(t *testing.T) {
	st := openLateRead(t)
	during(t, st, &st.stmts.timelineHeadSeq, `SELECT after_read(COALESCE(MAX(seq), 0)) FROM timeline_rows WHERE session_id = ? AND retired = 0`, func() error {
		return st.RetireTimelineAfter("se-1", 0)
	})
	if _, err := st.TimelineHeadSeq("se-1"); err != nil {
		t.Fatal(err)
	}
	if head, err := st.TimelineHeadSeq("se-1"); err != nil || head != 0 {
		t.Fatalf("head after a concurrent rewind: %d, %v", head, err)
	}
}

func TestReadDuringWriteDoesNotBringBackTheOldRecord(t *testing.T) {
	t.Run("project", func(t *testing.T) {
		st := openLateRead(t)
		during(t, st, &st.stmts.getProject, `SELECT after_read(data) FROM projects WHERE id = ?`, func() error {
			_, err := st.SaveProject(protocol.Project{ID: "p-1", Name: "new", Path: "/p"})
			return err
		})
		if _, _, err := st.GetProject("p-1"); err != nil {
			t.Fatal(err)
		}
		if p, ok, err := st.GetProject("p-1"); err != nil || !ok || p.Name != "new" {
			t.Fatalf("project after a concurrent rename: %q %v %v", p.Name, ok, err)
		}
	})
	t.Run("project path", func(t *testing.T) {
		st := openLateRead(t)
		during(t, st, &st.stmts.findProjectByPath, `SELECT after_read(data) FROM projects WHERE path = ?`, func() error { return st.DeleteProject("p-1") })
		if _, _, err := st.FindProjectByPath("/p"); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := st.FindProjectByPath("/p"); err != nil || ok {
			t.Fatalf("a deleted project is still found: %v %v", ok, err)
		}
	})
	t.Run("workspace", func(t *testing.T) {
		st := openLateRead(t)
		during(t, st, &st.stmts.getWorkspace, `SELECT after_read(data) FROM workspaces WHERE id = ?`, func() error {
			_, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", ProjectID: "p-1", Title: "new", Cwd: "/p"})
			return err
		})
		if _, _, err := st.GetWorkspace("ws-1"); err != nil {
			t.Fatal(err)
		}
		if w, ok, err := st.GetWorkspace("ws-1"); err != nil || !ok || w.Title != "new" {
			t.Fatalf("workspace after a concurrent rename: %q %v %v", w.Title, ok, err)
		}
	})
	t.Run("session", func(t *testing.T) {
		st := openLateRead(t)
		during(t, st, &st.stmts.getAgent, `SELECT after_read(data) FROM sessions WHERE id = ?`, func() error { return st.DeleteSession("se-1") })
		if _, _, err := st.GetSession("se-1"); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := st.GetSession("se-1"); err != nil || ok {
			t.Fatalf("a deleted session is still there: %v %v", ok, err)
		}
	})
	t.Run("credential", func(t *testing.T) {
		st := openLateRead(t)
		during(t, st, &st.stmts.principalForCredential, `SELECT after_read(p.data) FROM access_credentials c JOIN access_principals p ON p.id = c.principal_id WHERE c.token_hash = ?`, func() error {
			_, err := st.RevokePrincipal("pr-1")
			return err
		})
		if _, _, err := st.PrincipalForCredential("credential"); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := st.PrincipalForCredential("credential"); err != nil || ok {
			t.Fatalf("the old record came back: %v %v", ok, err)
		}
	})
}
