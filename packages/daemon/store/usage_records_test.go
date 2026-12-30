//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageHistory(t *testing.T) {
	st := openSearchStore(t)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	starts := []time.Time{day, day.AddDate(0, 0, 1), day.AddDate(0, 0, 2)}
	if h, err := st.UsageHistory(starts); err != nil || h.Since != nil || len(h.Rows) != 0 {
		t.Fatalf("empty history = %+v, %v", h, err)
	}
	save := func(id, provider string, at time.Time, in, cached, out int, cost float64) {
		t.Helper()
		if err := st.SaveUsageRecord(UsageRecord{TurnID: id, SessionID: "s", Provider: provider, EndedAt: at, Usage: protocol.SessionUsage{InputTokens: in, CachedInputTokens: cached, OutputTokens: out}, CostUSD: cost}); err != nil {
			t.Fatal(err)
		}
	}
	save("before", "codex", day.Add(-time.Second), 1000, 0, 0, 0)
	save("a", "codex", day, 10, 5, 1, 0)
	save("b", "codex", starts[1].Add(-time.Second), 20, 5, 2, 0)
	save("c", "claude", starts[1], 100, 0, 3, 0.5)
	save("c", "claude", starts[1], 100, 0, 3, 0.5)
	save("d", "claude", starts[2].AddDate(0, 3, 0), 7, 0, 0, 0)
	h, err := st.UsageHistory(starts)
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.UsageHistoryRow{
		{Start: starts[0], Provider: "codex", Turns: 2, InputTokens: 30, CachedInputTokens: 10, OutputTokens: 3},
		{Start: starts[1], Provider: "claude", Turns: 1, InputTokens: 100, OutputTokens: 3, CostUSD: 0.5},
		{Start: starts[2], Provider: "claude", Turns: 1, InputTokens: 7},
	}
	if len(h.Rows) != len(want) || !h.Since.Equal(day.Add(-time.Second)) {
		t.Fatalf("history = %+v", h)
	}
	for i := range want {
		if h.Rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, h.Rows[i], want[i])
		}
	}
	if u, err := st.UsageTokens(); err != nil || u["codex"].InputTokens != 1030 || u["claude"].OutputTokens != 3 {
		t.Errorf("totals = %+v, %v", u, err)
	}
}

func TestUsageHistoryOutlivesTheProject(t *testing.T) {
	st := openSearchStore(t)
	project, err := st.SaveProject(protocol.Project{ID: "p1", Name: "app", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "w1", ProjectID: project.ID, Title: "w", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "a", WorkspaceID: ws.ID, Provider: "codex", EndedAt: time.Now(), Usage: protocol.SessionUsage{InputTokens: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(project.ID); err != nil {
		t.Fatal(err)
	}
	h, err := st.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
	if err != nil || len(h.Rows) != 1 || h.Rows[0].ProjectID != project.ID || h.Rows[0].Project != "app" {
		t.Fatalf("history = %+v, %v", h, err)
	}
}

// A store of an earlier version keeps its records, and they count as ones whose cost is known.
func TestUsageRecordsOfAnEarlierVersion(t *testing.T) {
	dir := t.TempDir()
	old, err := openDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.Exec(`
		CREATE TABLE usage_records (turn_id TEXT PRIMARY KEY, session_id TEXT NOT NULL, project_id TEXT NOT NULL, project TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, ended_at INTEGER NOT NULL, input_tokens INTEGER NOT NULL, cached_input_tokens INTEGER NOT NULL, output_tokens INTEGER NOT NULL, cost_usd REAL NOT NULL) WITHOUT ROWID;
		INSERT INTO usage_records VALUES ('old', 's', '', '', 'claude', 'm', 1000, 1, 0, 1, 0.5);`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		st, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SaveUsageRecord(UsageRecord{TurnID: "new", SessionID: "s", Provider: "kaji", Workdir: "/work/repo", EndedAt: time.Now(), Usage: protocol.SessionUsage{InputTokens: 1}, CostUnknown: true}); err != nil {
			t.Fatal(err)
		}
		var known, unknown, workdir string
		if err := st.db.QueryRow(`SELECT (SELECT group_concat(turn_id) FROM usage_records WHERE cost_unknown = 0), (SELECT group_concat(turn_id) FROM usage_records WHERE cost_unknown = 1), (SELECT workdir FROM usage_records WHERE turn_id = 'new')`).Scan(&known, &unknown, &workdir); err != nil || known != "old" || unknown != "new" || workdir != "/work/repo" {
			t.Fatalf("known %q, unknown %q, workdir %q, %v", known, unknown, workdir, err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUsageHistoryWorkdirGrouping(t *testing.T) {
	st := openSearchStore(t)
	day := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t1", SessionID: "s1", Provider: "claude", Model: "sonnet", Workdir: "/repo/wt-a", EndedAt: day.Add(time.Hour), Usage: protocol.SessionUsage{InputTokens: 100, OutputTokens: 20}, CostUSD: 0.3}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t2", SessionID: "s2", Provider: "claude", Model: "sonnet", Workdir: "/repo/wt-b", EndedAt: day.Add(2 * time.Hour), Usage: protocol.SessionUsage{InputTokens: 200, OutputTokens: 40}, CostUSD: 0.6}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "t3", SessionID: "s1", Provider: "claude", Model: "sonnet", Workdir: "/repo/wt-a", EndedAt: day.Add(3 * time.Hour), Usage: protocol.SessionUsage{InputTokens: 50, OutputTokens: 10}, CostUSD: 0.15}); err != nil {
		t.Fatal(err)
	}
	h, err := st.UsageHistory([]time.Time{day})
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Rows) != 2 {
		t.Fatalf("len(Rows) = %d, want 2 (%+v)", len(h.Rows), h.Rows)
	}
	if h.Rows[0].Workdir != "/repo/wt-b" || h.Rows[0].Turns != 1 || h.Rows[0].InputTokens != 200 {
		t.Fatalf("row[0] = %+v", h.Rows[0])
	}
	if h.Rows[1].Workdir != "/repo/wt-a" || h.Rows[1].Turns != 2 || h.Rows[1].InputTokens != 150 {
		t.Fatalf("row[1] = %+v", h.Rows[1])
	}
}
