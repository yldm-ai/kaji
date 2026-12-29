package client

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func samplePass10CheckoutStatusEventJSON(b *testing.B) []byte {
	b.Helper()
	now := time.Date(2026, 12, 28, 9, 0, 0, 123456000, time.UTC)
	mergeable := true
	ev := struct {
		Cwd    string                  `json:"cwd"`
		Status protocol.CheckoutStatus `json:"status"`
	}{
		Cwd: "/workspace/kaji",
		Status: protocol.CheckoutStatus{
			Cwd:           "/workspace/kaji",
			IsGitRepo:     true,
			Branch:        "perf/pass10",
			BaseBranch:    "main",
			Upstream:      "origin/perf/pass10",
			Ahead:         2,
			Behind:        0,
			Dirty:         true,
			StagedCount:   1,
			ModifiedCount: 3,
			Untracked:     1,
			ChangedFiles:  5,
			Additions:     140,
			Deletions:     28,
			HeadSHA:       "0123456789abcdef0123456789abcdef01234567",
			HasOrigin:     true,
			Unmerged:      2,
			UpdatedAt:     now,
			Forge: &protocol.ForgeInfo{
				ID:           "github",
				Host:         "github.com",
				RepoPath:     "yldm-ai/kaji",
				WebURL:       "https://github.com/yldm-ai/kaji",
				CLIInstalled: true,
			},
			PullRequest: &protocol.PullRequestInfo{
				Number:           1270,
				Title:            "perf(daemon,protocol,client,cli): pass 10 optimizations",
				State:            "open",
				URL:              "https://github.com/yldm-ai/kaji/pull/1270",
				HeadBranch:       "perf/pass10",
				BaseBranch:       "main",
				Mergeable:        &mergeable,
				MergeStateStatus: "CLEAN",
				UpdatedAt:        now,
				HeadSHA:          "0123456789abcdef0123456789abcdef01234567",
				Forge:            "github",
				Checks: []protocol.CICheck{
					{Name: "test", Status: "completed", Conclusion: "success"},
					{Name: "lint", Status: "completed", Conclusion: "success"},
				},
			},
		},
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		b.Fatal(err)
	}
	return raw
}

func samplePass10WorkspaceJSON(b *testing.B) []byte {
	b.Helper()
	now := time.Date(2026, 12, 28, 9, 0, 0, 123456000, time.UTC)
	commentAt := now.Add(-3 * time.Minute)
	ws := protocol.Workspace{
		ID:               "ws-pass10-1",
		ProjectID:        "proj-pass10-1",
		Title:            "perf/pass10",
		TitleSource:      protocol.TitleSourceAuto,
		Cwd:              "/workspace/kaji/.worktrees/perf-pass10",
		Kind:             protocol.WorkspaceKindWorktree,
		Branch:           "perf/pass10",
		BaseBranch:       "main",
		Pinned:           true,
		LabelIDs:         []string{"lbl-perf", "lbl-daemon"},
		BoardStatus:      protocol.BoardInProgress,
		Env:              map[string]string{"KAJI_ENV": "dev", "GOFLAGS": "-trimpath"},
		ActiveSessionIDs: []string{"se-1", "se-2"},
		Sequence:         42,
		CreatedAt:        now.Add(-time.Hour),
		UpdatedAt:        now,
		OriginalWorkDir:  "/workspace/kaji",
		WorktreePort:     41234,
		Comment:          "Running pass 10 benchmarks",
		CommentUpdatedAt: &commentAt,
		CreatedBy:        protocol.ProvenanceCLI,
		Color:            "blue",
	}
	raw, err := json.Marshal(ws)
	if err != nil {
		b.Fatal(err)
	}
	return raw
}

func samplePass10SessionSnapshotJSON(b *testing.B) []byte {
	b.Helper()
	now := time.Date(2026, 12, 28, 9, 0, 0, 123456000, time.UTC)
	startedAt := now.Add(-20 * time.Second)
	pct := 65
	snap := protocol.SessionSnapshot{
		ID:            "se-pass10-1",
		WorkspaceID:   "ws-pass10-1",
		ProjectID:     "proj-pass10-1",
		Cwd:           "/workspace/kaji",
		Title:         "Optimize pass 10 hot paths",
		TitleSource:   protocol.TitleSourceAuto,
		Provider:      "claude",
		Model:         "claude-opus-4-6",
		Mode:          "auto",
		Status:        protocol.SessionStatusRunning,
		ActiveTurnID:  "turn-7",
		TurnStartedAt: &startedAt,
		Epoch:         1,
		LastSequence:  128,
		Sequence:      44,
		CreatedAt:     now.Add(-time.Hour),
		UpdatedAt:     now,
		Labels:        map[string]string{"track": "147", "area": "daemon"},
		Usage: &protocol.SessionUsage{
			InputTokens:            12400,
			CachedInputTokens:      8200,
			OutputTokens:           1950,
			TotalCostUSD:           0.425,
			ContextWindowMaxTokens: 200000,
			ContextWindowUsed:      22550,
		},
		Persistence: &protocol.SessionPersistenceHandle{
			Provider:          "claude",
			ProviderSessionID: "claude-sess-99",
		},
		Progress: &protocol.SessionProgress{
			Phase:      protocol.PhaseImplementing,
			Activity:   "Adding fast client event decoders",
			Percent:    &pct,
			Step:       2,
			Steps:      4,
			ReportedAt: &now,
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		b.Fatal(err)
	}
	return raw
}

func BenchmarkPass10DispatchCheckoutStatusEvent(b *testing.B) {
	raw := samplePass10CheckoutStatusEventJSON(b)
	var got protocol.CheckoutStatus
	c := &Client{handlers: EventHandlers{
		OnCheckoutStatus: func(_ string, st protocol.CheckoutStatus) { got = st },
	}}
	sm := protocol.SessionMessage{Type: protocol.MsgCheckoutStatusEvent, Data: raw}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.dispatchEvent(sm)
	}
	if got.Branch != "perf/pass10" {
		b.Fatalf("unexpected branch: %q", got.Branch)
	}
}

func BenchmarkPass10DispatchWorkspaceUpdateEvent(b *testing.B) {
	raw := samplePass10WorkspaceJSON(b)
	var got protocol.Workspace
	c := &Client{handlers: EventHandlers{
		OnWorkspaceUpdate: func(w protocol.Workspace) { got = w },
	}}
	sm := protocol.SessionMessage{Type: protocol.MsgWorkspaceUpdateEvent, Data: raw}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.dispatchEvent(sm)
	}
	if got.ID != "ws-pass10-1" {
		b.Fatalf("unexpected id: %q", got.ID)
	}
}

func BenchmarkPass10DispatchSessionUpdateEvent(b *testing.B) {
	raw := samplePass10SessionSnapshotJSON(b)
	var got protocol.SessionSnapshot
	c := &Client{handlers: EventHandlers{
		OnSessionUpdate: func(s protocol.SessionSnapshot) { got = s },
	}}
	sm := protocol.SessionMessage{Type: protocol.MsgSessionUpdateEvent, Data: raw}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.dispatchEvent(sm)
	}
	if got.ID != "se-pass10-1" {
		b.Fatalf("unexpected id: %q", got.ID)
	}
}

func TestPass10ClientFastDecodersExactParity(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 123456000, time.UTC)
	mergeable := true
	pct := 65
	startedAt := now.Add(-15 * time.Second)
	csEv := protocol.CheckoutStatusEvent{
		Cwd: "/workspace/kaji",
		Status: protocol.CheckoutStatus{
			Cwd: "/workspace/kaji", IsGitRepo: true, Branch: "perf/pass10", BaseBranch: "main",
			Dirty: true, Additions: 42, Deletions: 7, UpdatedAt: now,
			Forge:       &protocol.ForgeInfo{ID: "github", Host: "github.com", RepoPath: "yldm-ai/kaji", CLIInstalled: true},
			PullRequest: &protocol.PullRequestInfo{Number: 1270, Title: "pass 10", State: "open", URL: "https://example.com/1270", Mergeable: &mergeable, UpdatedAt: now, Checks: []protocol.CICheck{{Name: "ci", Status: "completed", Conclusion: "success"}}},
		},
	}
	ws := protocol.Workspace{
		ID: "ws-1", ProjectID: "p-1", Title: "pass10", Cwd: "/workspace/kaji", Kind: protocol.WorkspaceKindWorktree,
		Branch: "perf/pass10", LabelIDs: []string{"l1"}, Env: map[string]string{"A": "1"},
		CheckoutStatus: &csEv.Status, ActiveSessionIDs: []string{"se-1"}, Sequence: 9, CreatedAt: now, UpdatedAt: now,
	}
	snap := protocol.SessionSnapshot{
		ID: "se-1", WorkspaceID: "ws-1", Cwd: "/workspace/kaji", Title: "pass10", Provider: "claude",
		Status: protocol.SessionStatusRunning, TurnStartedAt: &startedAt, Epoch: 1, LastSequence: 10, Sequence: 2,
		CreatedAt: now, UpdatedAt: now, Labels: map[string]string{"k": "v"},
		Usage:       &protocol.SessionUsage{InputTokens: 100, OutputTokens: 50, TotalCostUSD: 0.125},
		Persistence: &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: "cs-1"},
		Progress:    &protocol.SessionProgress{Phase: protocol.PhaseImplementing, Percent: &pct, ReportedAt: &now},
	}

	rawCS, _ := json.Marshal(csEv)
	if !likeJSON[protocol.CheckoutStatusEvent](t, rawCS) {
		t.Fatal("expected jsonUnmarshal to decode realistic CheckoutStatusEvent payload")
	}
	rawWS, _ := json.Marshal(ws)
	if !likeJSON[protocol.Workspace](t, rawWS) {
		t.Fatal("expected jsonUnmarshal to decode realistic Workspace payload")
	}
	rawSnap, _ := json.Marshal(snap)
	if !likeJSON[protocol.SessionSnapshot](t, rawSnap) {
		t.Fatal("expected jsonUnmarshal to decode realistic SessionSnapshot payload")
	}
}
