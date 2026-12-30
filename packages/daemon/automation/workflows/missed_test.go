//go:build !js

package workflows

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A cron start that came while no daemon ran is made up for once, and not from data that says nothing about the time.
func TestMissedCronStartIsMadeUpOnce(t *testing.T) {
	for _, known := range []bool{true, false} {
		dir := t.TempDir()
		st, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		due := time.Now().Add(-2 * time.Hour).In(cronwake.Zone())
		if _, err := st.SaveWorkflow(protocol.WorkflowSpec{ID: "nightly", Name: "nightly", Trigger: fmt.Sprintf("cron:%d %d * * *", due.Minute(), due.Hour()), Steps: []protocol.WorkflowStep{{ID: "ok", Name: "ok", Kind: "gate", Prompt: "Go on?"}}}); err != nil {
			t.Fatal(err)
		}
		if known {
			if err := st.MarkSchedulesSeen(time.Now().Add(-3 * time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		_ = st.Close()
		db, err := sql.Open("sqlite", filepath.Join(dir, "kaji.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE workflows SET data = json_set(data, '$.updatedAt', '2026-01-01T00:00:00Z')`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if st, err = store.Open(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		eng, _ := newTestEngine(t, st, nil)
		eng.reconcileCron(time.Now(), false)
		eng.reconcileCron(time.Now(), false)
		want := 0
		if known {
			want = 1
		}
		if runs, err := eng.ListRuns("nightly", 10); err != nil || len(runs) != want {
			t.Fatalf("time known %v: %d runs, %v", known, len(runs), err)
		}
		next, _ := newTestEngine(t, st, nil)
		if len(next.missedStarts) != 0 {
			t.Fatalf("made up for twice: %+v", next.missedStarts)
		}
	}
}
