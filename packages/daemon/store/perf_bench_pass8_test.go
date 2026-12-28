//go:build !js

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func sampleSessionWithProgressAndLimits(now time.Time) protocol.SessionSnapshot {
	pct := 65
	turnMin := 30
	turnCost := 2.5
	maxCost := 15.0
	return protocol.SessionSnapshot{
		ID:           "se-pass8-1",
		WorkspaceID:  "ws-pass8-1",
		ProjectID:    "proj-pass8-1",
		Cwd:          "/repo/worktree",
		Title:        "Optimize daemon hot paths",
		Provider:     "claude",
		Model:        "claude-opus-4-6",
		Status:       protocol.SessionStatusRunning,
		ActiveTurnID: "turn-42",
		Epoch:        1,
		LastSequence: 12,
		Sequence:     5,
		CreatedAt:    now.Add(-time.Hour),
		UpdatedAt:    now,
		Progress: &protocol.SessionProgress{
			Phase:       protocol.PhaseImplementing,
			Activity:    "Adding fast JSON codec for progress and limits",
			Percent:     &pct,
			Step:        3,
			Steps:       5,
			Needs:       []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "confirm migration", Since: now.Add(-10 * time.Minute), Routine: true}},
			PullRequest: "https://github.com/acme/repo/pull/99",
			Tests:       &protocol.SessionTestResults{Passed: 42, Failed: 1, Skipped: 2, Summary: "go test ./...", At: now.Add(-2 * time.Minute)},
			ReportedAt:  &now,
			Todo:        &protocol.SessionTodoProgress{Done: 3, Total: 5, Current: "Run benchmarks", At: now},
		},
		Limits: &protocol.SessionLimits{
			TurnMaxMinutes: &turnMin,
			TurnMaxCostUSD: &turnCost,
			MaxCostUSD:     &maxCost,
			Budget:         &protocol.ChildBudget{Turns: 10, Tokens: 100000, CostUSD: 5.0, TurnsUsed: 2, TokensUsed: 15000, CostUsedUSD: 0.75},
			CostUsedUSD:    1.25,
			Stop:           &protocol.TurnLimit{StopID: "stop-1", Kind: protocol.LimitTurnCost, Measure: protocol.LimitMeasureUSD, Limit: 2.5, Used: 2.6, TurnID: "turn-41", Until: now.Add(time.Hour)},
		},
		Finish: &protocol.SessionFinish{
			At:           now,
			Kept:         &protocol.SessionKept{Cause: protocol.KeepUnpushed, Commits: 2, Branch: "feat/pass8"},
			AutoArchived: true,
		},
	}
}

func TestPass8StoreSessionCodecAndCacheParity(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 123456000, time.UTC)
	snap := sampleSessionWithProgressAndLimits(now)

	// 1. Fast JSON encode must be byte-for-byte identical to encoding/json.Marshal.
	wantJSON, err := json.Marshal(&snap)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, ok := appendSessionSnapshotJSONFast(nil, &snap)
	if !ok {
		t.Fatal("appendSessionSnapshotJSONFast returned ok=false for session with Progress, Limits, and Finish.Kept")
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("fast session JSON mismatch:\n got: %s\nwant: %s", gotJSON, wantJSON)
	}

	// 2. Fast JSON decode must match encoding/json.Unmarshal.
	var gotDecoded, wantDecoded protocol.SessionSnapshot
	if !parseSessionSnapshotFast(string(gotJSON), &gotDecoded) {
		t.Fatal("parseSessionSnapshotFast returned ok=false")
	}
	if err := json.Unmarshal(wantJSON, &wantDecoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDecoded, wantDecoded) {
		t.Fatalf("fast decode mismatch:\n got: %+v\nwant: %+v", gotDecoded, wantDecoded)
	}

	// 3. Store cache must cache sessions with Progress/Limits and isolate mutations.
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if !sessionCacheable(&snap) {
		t.Fatal("expected session with Progress and Limits to be cacheable")
	}
	saved, err := st.SaveSession(snap)
	if err != nil {
		t.Fatal(err)
	}
	read1, ok, err := st.GetSession(saved.ID)
	if err != nil || !ok {
		t.Fatalf("GetSession: ok=%v err=%v", ok, err)
	}
	*read1.Progress.Percent = 99
	read1.Progress.Needs[0].Text = "mutated"
	*read1.Limits.TurnMaxMinutes = 999
	read1.Limits.Budget.TurnsUsed = 999
	read2, ok, err := st.GetSession(saved.ID)
	if err != nil || !ok {
		t.Fatalf("GetSession 2: ok=%v err=%v", ok, err)
	}
	if *read2.Progress.Percent != 65 || read2.Progress.Needs[0].Text != "confirm migration" || *read2.Limits.TurnMaxMinutes != 30 || read2.Limits.Budget.TurnsUsed != 2 {
		t.Fatalf("cache isolation broken: %+v %+v", read2.Progress, read2.Limits)
	}
}

func TestPass8StoreCachesProjectsPRRefsRulesAndTasks(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Projects cache + isolation + invalidation
	p, err := st.SaveProject(protocol.Project{
		ID:                 "p1",
		Name:               "kaji",
		Path:               "/repo/kaji",
		IsGitRepo:          true,
		RemoteURL:          "https://github.com/yldm-ai/kaji.git",
		AllowedSetupHashes: []string{"h1"},
		SharedPaths:        []string{"node_modules"},
		Scripts:            []protocol.ScriptConfig{{ID: "s1", Name: "test", Command: "go test", Env: map[string]string{"A": "1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotP, ok, err := st.GetProject(p.ID)
	if err != nil || !ok || gotP.Name != "kaji" {
		t.Fatalf("GetProject: %+v %v %v", gotP, ok, err)
	}
	gotP.Scripts[0].Env["A"] = "mutated"
	gotP.SharedPaths[0] = "mutated"
	gotP2, _, err := st.FindProjectByPath("/repo/kaji")
	if err != nil || gotP2.Scripts[0].Env["A"] != "1" || gotP2.SharedPaths[0] != "node_modules" {
		t.Fatalf("project cache mutation leaked: %+v", gotP2)
	}
	listP, err := st.ListProjects()
	if err != nil || len(listP) != 1 {
		t.Fatalf("ListProjects: %d %v", len(listP), err)
	}

	// PR refs cache + empty hit + invalidation
	emptyRefs, err := st.ListSessionPRRefs("se-empty")
	if err != nil || len(emptyRefs) != 0 {
		t.Fatalf("empty PR refs: %+v %v", emptyRefs, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	mergeable := true
	ref := protocol.SessionPRRef{
		SessionID:   "se-1",
		Origin:      protocol.SessionPRRefCreated,
		FirstSeenAt: now,
		ChangeRequestRef: protocol.ChangeRequestRef{
			URL:    "https://github.com/acme/repo/pull/10",
			Number: 10,
		},
		Status:    &protocol.ChangeRequestStatus{State: "open", Mergeable: &mergeable, Checks: []protocol.ChangeRequestCheck{{ID: "c1", Name: "ci", State: "passed"}}},
		CheckedAt: &now,
	}
	if err := st.SaveSessionPRRef(ref); err != nil {
		t.Fatal(err)
	}
	refs, err := st.ListSessionPRRefs("se-1")
	if err != nil || len(refs) != 1 || refs[0].Number != 10 {
		t.Fatalf("ListSessionPRRefs: %+v %v", refs, err)
	}
	*refs[0].Status.Mergeable = false
	refs[0].Status.Checks[0].State = "failed"
	refs2, err := st.ListSessionPRRefs("se-1")
	if err != nil || !*refs2[0].Status.Mergeable || refs2[0].Status.Checks[0].State != "passed" {
		t.Fatalf("PR ref cache isolation failed: %+v", refs2)
	}
	if err := st.DeleteSessionPRRefs("se-1"); err != nil {
		t.Fatal(err)
	}
	refs3, err := st.ListSessionPRRefs("se-1")
	if err != nil || len(refs3) != 0 {
		t.Fatalf("expected deleted PR refs to be invalidated, got %+v %v", refs3, err)
	}

	// Rules cache + DeleteProject invalidation
	if _, err := st.SaveRule(protocol.StoredRule{ID: "r1", Scope: protocol.RuleScopeProject, ProjectID: "p1", Body: "run tests", Version: 1}); err != nil {
		t.Fatal(err)
	}
	rules, err := st.ListRules()
	if err != nil || len(rules) != 1 {
		t.Fatalf("ListRules: %+v %v", rules, err)
	}
	if err := st.DeleteProject("p1"); err != nil {
		t.Fatal(err)
	}
	rulesAfter, err := st.ListRules()
	if err != nil || len(rulesAfter) != 0 {
		t.Fatalf("expected DeleteProject to invalidate rules cache, got %+v %v", rulesAfter, err)
	}

	// CopyTaskRecords preserves newer local acceptance
	localAcc := &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "evan", Note: "lgtm", At: now.Add(time.Hour)}
	if err := st.CopyTaskRecords("srv-remote", []protocol.TaskRecord{{ID: "tk-1", SessionID: "se-1", Status: protocol.TaskDone, Acceptance: localAcc}}, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if err := st.CopyTaskRecords("srv-remote", []protocol.TaskRecord{{ID: "tk-1", SessionID: "se-1", Status: protocol.TaskDone, Acceptance: &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "old", At: now}}}, []int64{2}); err != nil {
		t.Fatal(err)
	}
	gotTask, ok, err := st.TaskRecord("srv-remote", "tk-1")
	if err != nil || !ok || gotTask.Acceptance == nil || gotTask.Acceptance.Status != protocol.TaskAccepted {
		t.Fatalf("CopyTaskRecords did not preserve newer acceptance: %+v %v %v", gotTask, ok, err)
	}
}

func BenchmarkStoreGetProject_Pass8(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveProject(protocol.Project{ID: "p1", Name: "kaji", Path: "/repo/kaji", IsGitRepo: true, RemoteURL: "https://github.com/yldm-ai/kaji.git"}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, ok, err := st.GetProject("p1")
		if err != nil || !ok || p.ID != "p1" {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreListProjects_Pass8(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 20; i++ {
		if _, err := st.SaveProject(protocol.Project{ID: fmt.Sprintf("p%02d", i), Name: fmt.Sprintf("proj-%02d", i), Path: fmt.Sprintf("/repo/p%02d", i), IsGitRepo: true}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		list, err := st.ListProjects()
		if err != nil || len(list) != 20 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreListSessionPRRefs_Empty_Pass8(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	// Warm cache
	if _, err := st.ListSessionPRRefs("se-none"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		refs, err := st.ListSessionPRRefs("se-none")
		if err != nil || len(refs) != 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreSessionWithProgressAndLimits_Pass8(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	snap := sampleSessionWithProgressAndLimits(now)
	if _, err := st.SaveSession(snap); err != nil {
		b.Fatal(err)
	}
	b.Run("GetSession", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			got, ok, err := st.GetSession(snap.ID)
			if err != nil || !ok || got.Progress == nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SaveSession", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			snap.LastSequence = int64(i)
			if _, err := st.SaveSession(snap); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkStoreCopyTaskRecords_200_Pass8(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	recs := make([]protocol.TaskRecord, 200)
	revs := make([]int64, 200)
	for i := range recs {
		recs[i] = protocol.TaskRecord{
			ID:        fmt.Sprintf("tk-%04d", i),
			SessionID: fmt.Sprintf("se-%04d", i),
			Title:     fmt.Sprintf("Task %d", i),
			Status:    protocol.TaskRunning,
			CreatedAt: now,
			UpdatedAt: now,
		}
		revs[i] = int64(i + 1)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := st.CopyTaskRecords("srv-remote", recs, revs); err != nil {
			b.Fatal(err)
		}
	}
}
