//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass25StorePRRefs_List50(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	for i := range 50 {
		if err := st.SaveSessionPRRef(protocol.SessionPRRef{
			SessionID:   fmt.Sprintf("se-%02d", i%10),
			Origin:      protocol.SessionPRRefCreated,
			FirstSeenAt: now,
			ChangeRequestRef: protocol.ChangeRequestRef{
				URL:         fmt.Sprintf("https://github.com/acme/repo/pull/%d", i+1),
				Forge:       "github",
				Host:        "github.com",
				ProjectPath: "acme/repo",
				Number:      i + 1,
			},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		refs, err := st.ListSessionPRRefs("")
		if err != nil || len(refs) != 50 {
			b.Fatalf("refs=%d err=%v", len(refs), err)
		}
	}
}

func BenchmarkPass25StoreReviewRuns_GetByIDAndReviewer(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := range 20 {
		if _, err := st.SaveReviewRun(protocol.ReviewRun{
			ID:                fmt.Sprintf("rev-%02d", i),
			WorkspaceID:       "ws-1",
			SessionID:         "se-1",
			ReviewerSessionID: fmt.Sprintf("se-rev-%02d", i),
			Status:            protocol.ReviewStatusRunning,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r1, ok1, err := st.GetReviewRun("rev-10")
		if err != nil || !ok1 || r1.ID != "rev-10" {
			b.Fatalf("GetReviewRun: ok=%v err=%v", ok1, err)
		}
		r2, ok2, err := st.ReviewRunByReviewer("se-rev-10")
		if err != nil || !ok2 || r2.ID != "rev-10" {
			b.Fatalf("ReviewRunByReviewer: ok=%v err=%v", ok2, err)
		}
	}
}

func BenchmarkPass25StoreRestacks_SaveGetList(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := range 15 {
		if _, err := st.SaveRestack(protocol.Restack{
			ID:          fmt.Sprintf("rs-%02d", i),
			WorkspaceID: fmt.Sprintf("ws-%02d", i),
			Status:      protocol.RestackPending,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r, ok, err := st.GetRestack("rs-07")
		if err != nil || !ok || r.ID != "rs-07" {
			b.Fatalf("GetRestack: ok=%v err=%v", ok, err)
		}
		list, err := st.ListPendingRestacks()
		if err != nil || len(list) != 15 {
			b.Fatalf("ListPendingRestacks: len=%d err=%v", len(list), err)
		}
	}
}

func BenchmarkPass25StoreSessionMoves_ListAndImport(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := range 20 {
		if err := st.SaveSessionMove(protocol.SessionMoveSnapshot{
			ID:        fmt.Sprintf("mv-%02d", i),
			SessionID: fmt.Sprintf("se-%02d", i),
			HostID:    "host-1",
			Mode:      "move",
			Phase:     "done",
		}); err != nil {
			b.Fatal(err)
		}
	}
	if err := st.SaveSessionImport(SessionImportRecord{
		CopyID: "copy-1",
		Status: SessionImportDone,
		Worktree: &SessionImportWorktree{
			RepoRoot: "/workspace/repo",
			Branch:   "feat/x",
			Dir:      "/workspace/wt",
		},
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		moves, err := st.ListSessionMoves(20)
		if err != nil || len(moves) != 20 {
			b.Fatalf("ListSessionMoves: len=%d err=%v", len(moves), err)
		}
		rec, ok, err := st.GetSessionImport("copy-1")
		if err != nil || !ok || rec.CopyID != "copy-1" {
			b.Fatalf("GetSessionImport: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPass25StoreArenaResults_List50(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	for i := range 50 {
		if err := st.SaveArenaResult(protocol.ArenaResult{
			GroupID:   fmt.Sprintf("grp-%02d", i),
			ProjectID: "proj-1",
			DecidedAt: now.Add(time.Duration(i) * time.Minute),
			Entries: []protocol.ArenaEntry{
				{WorkspaceID: "ws-1", Provider: "claude", Model: "sonnet", Kept: true},
				{WorkspaceID: "ws-2", Provider: "codex", Model: "gpt-6"},
			},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := st.ArenaResults("proj-1")
		if err != nil || len(got) != 50 {
			b.Fatalf("ArenaResults: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPass25StoreHandOrder_Read(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	names := make([]string, 25)
	for i := range names {
		names[i] = fmt.Sprintf("prompt-%02d", i)
	}
	if _, err := st.OrderPrompts(names); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := st.PromptOrder()
		if err != nil || len(got) != 25 {
			b.Fatalf("PromptOrder: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPass25StoreMirrors_List20(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := range 20 {
		if err := st.SaveMirror(MirrorRecord{
			Mirror: protocol.MirrorSnapshot{
				ID:          fmt.Sprintf("mir-%02d", i),
				WorkspaceID: fmt.Sprintf("ws-%02d", i),
				TargetDir:   "/tmp/mirror",
				Mode:        "live",
				State:       "live",
			},
			StatusHash: "abc123def456",
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := st.ListMirrors()
		if err != nil || len(got) != 20 {
			b.Fatalf("ListMirrors: len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkPass25StorePromptUses_List20(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	for i := range 20 {
		if err := st.KeepPromptUse(protocol.PromptUse{
			Prompt:      "review",
			Scope:       protocol.PromptScopeRepo,
			Repository:  "github.com/acme/repo",
			SessionID:   fmt.Sprintf("se-%02d", i),
			WorkspaceID: "ws-1",
			Fields:      map[string]string{"target": "main", "focus": "perf"},
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := st.PromptUses("review", protocol.PromptScopeRepo, "github.com/acme/repo")
		if err != nil || len(got) == 0 {
			b.Fatalf("PromptUses: len=%d err=%v", len(got), err)
		}
	}
}
