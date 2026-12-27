//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func sampleServerSessionPass8(now time.Time) protocol.SessionSnapshot {
	pct := 55
	turnMin := 45
	maxCost := 20.0
	return protocol.SessionSnapshot{
		ID:           "se-srv-pass8",
		WorkspaceID:  "ws-srv-pass8",
		ProjectID:    "proj-srv-pass8",
		Cwd:          "/repo/kaji",
		Title:        "Pass 8 optimization",
		Provider:     "claude",
		Model:        "claude-opus-4-6",
		Status:       protocol.SessionStatusRunning,
		ActiveTurnID: "turn-7",
		Epoch:        1,
		LastSequence: 10,
		Sequence:     3,
		CreatedAt:    now.Add(-time.Hour),
		UpdatedAt:    now,
		Progress: &protocol.SessionProgress{
			Phase:       protocol.PhaseImplementing,
			Activity:    "Benchmarking control center ticks",
			Percent:     &pct,
			Step:        2,
			Steps:       4,
			Needs:       []protocol.SessionNeed{{Kind: protocol.NeedDecision, Text: "pick cache bound", Since: now.Add(-5 * time.Minute), Routine: true}},
			PullRequest: "https://github.com/yldm-ai/kaji/pull/815",
			Tests:       &protocol.SessionTestResults{Passed: 50, Failed: 0, Summary: "go test", At: now},
			ReportedAt:  &now,
			Todo:        &protocol.SessionTodoProgress{Done: 2, Total: 4, Current: "Add tests", At: now},
		},
		Limits: &protocol.SessionLimits{
			TurnMaxMinutes: &turnMin,
			MaxCostUSD:     &maxCost,
			Budget:         &protocol.ChildBudget{Turns: 5, CostUSD: 3.0, TurnsUsed: 1, CostUsedUSD: 0.4},
			CostUsedUSD:    0.85,
		},
		Finish: &protocol.SessionFinish{
			At:   now,
			Kept: &protocol.SessionKept{Cause: protocol.KeepOpenPR, PullRequest: 815},
		},
	}
}

func TestPass8ServerFastSessionJSONAndHashParity(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 500000000, time.UTC)
	snap := sampleServerSessionPass8(now)

	want, err := json.Marshal(&snap)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := appendSessionSnapshotJSONFast(nil, &snap)
	if !ok {
		t.Fatal("appendSessionSnapshotJSONFast returned ok=false")
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("session JSON mismatch:\n got: %s\nwant: %s", got, want)
	}

	// Verify typed structHasher matches reflection hashValue byte-for-byte.
	shFast := newStructHasher()
	fpFast := shFast.hashSessionSnapshot(&snap)
	shRefl := newStructHasher()
	shRefl.hashValue(reflect.ValueOf(&snap).Elem(), false)
	fpRefl := shRefl.sum()
	if fpFast != fpRefl {
		t.Fatalf("hashSessionSnapshot fingerprint mismatch with reflection: fast=%v refl=%v", fpFast, fpRefl)
	}
}

func TestPass8TaskRecordEqualParity(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	base := protocol.TaskRecord{
		ID:           "tk-1",
		Key:          "TASK-1",
		Title:        "Optimize task ledger",
		Prompt:       "Optimize task ledger",
		DispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskBySession, SessionID: "se-0"},
		ServerID:     "srv-1",
		Provider:     "claude",
		Model:        "opus",
		SessionID:    "se-1",
		WorkspaceID:  "ws-1",
		Branch:       "perf/pass8",
		Worktree:     "/repo/wt",
		Status:       protocol.TaskRunning,
		Phase:        "editing",
		Progress:     &protocol.TaskProgress{Done: 1, Total: 3, Step: "edit"},
		Needs:        []protocol.TaskNeed{{Kind: "permission", Text: "run test", Since: now}},
		PullRequests: []protocol.TaskPullRequest{{URL: "https://github.com/a/b/pull/1", Number: 1, State: "open", Checks: "pending", Rollout: &protocol.TaskRollout{Version: "1.0.0", SeenAt: now}}},
		Acceptance:   &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "evan", Note: "ok", At: now},
		CreatedAt:    now,
		UpdatedAt:    now,
		FinishedAt:   &now,
		History:      []protocol.TaskEvent{{At: now, Type: protocol.HookSessionState, Status: protocol.TaskRunning}},
	}
	clone := base
	clone.Progress = new(*base.Progress)
	clone.Needs = append([]protocol.TaskNeed(nil), base.Needs...)
	clone.PullRequests = append([]protocol.TaskPullRequest(nil), base.PullRequests...)
	clone.PullRequests[0].Rollout = new(*base.PullRequests[0].Rollout)
	clone.Acceptance = new(*base.Acceptance)
	clone.FinishedAt = new(*base.FinishedAt)
	clone.History = append([]protocol.TaskEvent(nil), base.History...)

	if !taskRecordEqual(&base, &clone) {
		t.Fatal("expected identical task records to be equal")
	}

	mutators := []struct {
		name string
		fn   func(*protocol.TaskRecord)
	}{
		{"title", func(r *protocol.TaskRecord) { r.Title = "other" }},
		{"progress", func(r *protocol.TaskRecord) { r.Progress.Done = 2 }},
		{"pr_state", func(r *protocol.TaskRecord) { r.PullRequests[0].State = "merged" }},
		{"pr_rollout", func(r *protocol.TaskRecord) { r.PullRequests[0].Rollout.Version = "1.0.1" }},
		{"need", func(r *protocol.TaskRecord) { r.Needs[0].Text = "changed" }},
		{"acceptance", func(r *protocol.TaskRecord) { r.Acceptance.Status = protocol.TaskRejected }},
		{"history", func(r *protocol.TaskRecord) { r.History = append(r.History, protocol.TaskEvent{At: now, Type: protocol.HookPRMerged}) }},
		{"finished_nil", func(r *protocol.TaskRecord) { r.FinishedAt = nil }},
	}
	for _, m := range mutators {
		mod := clone
		mod.Progress = new(*clone.Progress)
		mod.Needs = append([]protocol.TaskNeed(nil), clone.Needs...)
		mod.PullRequests = append([]protocol.TaskPullRequest(nil), clone.PullRequests...)
		mod.PullRequests[0].Rollout = new(*clone.PullRequests[0].Rollout)
		mod.Acceptance = new(*clone.Acceptance)
		mod.FinishedAt = new(*clone.FinishedAt)
		mod.History = append([]protocol.TaskEvent(nil), clone.History...)
		m.fn(&mod)
		if taskRecordEqual(&base, &mod) {
			t.Fatalf("mutation %s was not detected by taskRecordEqual", m.name)
		}
	}
}

func BenchmarkServerSessionSnapshotMarshal_WithProgressAndLimits_Pass8(b *testing.B) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	snap := sampleServerSessionPass8(now)
	b.Run("FastPath", func(b *testing.B) {
		b.ReportAllocs()
		var buf []byte
		for i := 0; i < b.N; i++ {
			var ok bool
			buf, ok = appendSessionSnapshotJSONFast(buf[:0], &snap)
			if !ok {
				b.Fatal("expected fast path")
			}
		}
	})
	b.Run("StdlibJSON", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := json.Marshal(&snap); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestPass8ControlCenterSaveStateAndStall(t *testing.T) {
	d := newPass7TestDaemon(t)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.ControlCenter.Enabled = true
		c.ControlCenter.WebhookURL = "https://example.invalid/hook"
		c.ControlCenter.NoProgressAfter = "10m"
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	old := now.Add(-30 * time.Minute)
	recent := now.Add(-2 * time.Minute)
	c := newControlCenter(d, []protocol.ControlSession{
		{
			HookSession: protocol.HookSession{ID: "parent-ok", Title: "Parent OK", Provider: "claude"},
			State:       protocol.HookStateWaiting,
			ProgressAt:  &old,
		},
		{
			HookSession: protocol.HookSession{ID: "child-ok", ParentSessionID: "parent-ok", Title: "Child OK", Provider: "claude"},
			State:       protocol.HookStateRunning,
			ProgressAt:  &recent,
		},
		{
			HookSession: protocol.HookSession{ID: "parent-stuck", Title: "Parent Stuck", Provider: "claude"},
			State:       protocol.HookStateWaiting,
			ProgressAt:  &old,
		},
	})
	defer c.close()
	c.local.followedSince = now.Add(-time.Hour)

	c.saveState()
	if len(c.written) == 0 || c.savedRev != c.stateRev {
		t.Fatalf("expected initial saveState to write state (written=%d savedRev=%d stateRev=%d)", len(c.written), c.savedRev, c.stateRev)
	}
	prevRev := c.savedRev
	c.saveState()
	if c.savedRev != prevRev {
		t.Fatalf("expected unchanged saveState to keep savedRev=%d, got %d", prevRev, c.savedRev)
	}

	c.mu.Lock()
	c.stallLocked(c.local, c.config(), now)
	_, parentOKStalled := c.local.stalled["parent-ok"]
	_, parentStuckStalled := c.local.stalled["parent-stuck"]
	c.mu.Unlock()
	if parentOKStalled {
		t.Fatal("parent-ok should not be stalled while child-ok has recent progress")
	}
	if !parentStuckStalled {
		t.Fatal("parent-stuck should be marked stalled")
	}
	c.saveState()
	if c.savedRev == prevRev {
		t.Fatal("expected stallLocked mutation to advance stateRev and trigger saveState")
	}
}

func BenchmarkControlCenterStallAndSaveStateNoop_200Sessions_Pass8(b *testing.B) {
	d := newBenchDaemon(b)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.ControlCenter.Enabled = true
		c.ControlCenter.WebhookURL = "https://example.invalid/hook"
	}); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	recent := now.Add(-time.Minute)
	sessions := make([]protocol.ControlSession, 200)
	for i := range sessions {
		state := protocol.HookStateRunning
		parentID := ""
		if i%5 == 0 {
			state = protocol.HookStateWaiting
		} else if i%5 == 1 {
			parentID = fmt.Sprintf("se-%03d", i-1)
		}
		sessions[i] = protocol.ControlSession{
			HookSession: protocol.HookSession{
				ID:              fmt.Sprintf("se-%03d", i),
				Title:           fmt.Sprintf("Session %d", i),
				ParentSessionID: parentID,
				Provider:        "claude",
			},
			State:      state,
			ProgressAt: &recent,
		}
	}
	c := newControlCenter(d, sessions)
	defer c.close()
	// Initial write
	c.saveState()

	b.Run("SaveState_Unchanged", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			c.saveState()
		}
	})

	cfg := c.config()
	b.Run("StallLocked_200Active", func(b *testing.B) {
		b.ReportAllocs()
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := 0; i < b.N; i++ {
			c.stallLocked(c.local, cfg, now)
		}
	})

	b.Run("EscalateLocked_200Active", func(b *testing.B) {
		b.ReportAllocs()
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := 0; i < b.N; i++ {
			c.escalateLocked(c.local, cfg, now)
		}
	})
}

func BenchmarkTaskRecordEqual_Pass8(b *testing.B) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	r := protocol.TaskRecord{
		ID:           "tk-bench",
		Title:        "Benchmark task record equality",
		ServerID:     "srv-1",
		SessionID:    "se-1",
		Status:       protocol.TaskRunning,
		Phase:        "implementing",
		Progress:     &protocol.TaskProgress{Done: 2, Total: 5, Step: "coding"},
		PullRequests: []protocol.TaskPullRequest{{URL: "https://github.com/a/b/pull/1", Number: 1, State: "open"}},
		CreatedAt:    now,
		UpdatedAt:    now,
		History:      []protocol.TaskEvent{{At: now, Type: protocol.HookSessionState, Status: protocol.TaskRunning}},
	}
	r2 := r
	b.Run("TypedEqual", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if !taskRecordEqual(&r, &r2) {
				b.Fatal("expected equal")
			}
		}
	})
	b.Run("DoubleJSONMarshal_Baseline", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			a, _ := json.Marshal(r)
			c, _ := json.Marshal(r2)
			if string(a) != string(c) {
				b.Fatal("expected equal")
			}
		}
	})
}
