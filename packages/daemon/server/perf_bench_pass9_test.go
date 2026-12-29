//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass9MarshalEvent_TerminalUpdate(b *testing.B) {
	ti := protocol.TerminalInfo{
		ID:             "term-1",
		WorkspaceID:    "ws-1",
		Title:          "zsh — kaji",
		Cwd:            "/workspace/kaji",
		Shell:          "/bin/zsh",
		Rows:           40,
		Cols:           120,
		Slot:           1,
		Active:         true,
		Busy:           true,
		CreatedAt:      time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC),
		Activity:       &protocol.TerminalActivity{State: protocol.TerminalActivityWorking, ChangedAt: 1798365600000},
		CommandRunning: true,
		ProfileID:      "prof-default",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionEvent(protocol.MsgTerminalUpdateEvent, ti)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass9MarshalEvent_FileUpdate(b *testing.B) {
	fu := protocol.FileUpdatePayload{
		SubscriptionID: "sub-file-42",
		Version: protocol.FileVersion{
			Status:     protocol.FileVersionReady,
			Cwd:        "/workspace/kaji",
			Path:       "packages/daemon/server/watcher.go",
			Size:       23456,
			ModifiedAt: "2026-12-27T11:00:00.123456789Z",
			Revision:   "1798365600123456789:23456:98765",
			Kind:       protocol.FileKindText,
			MimeType:   "text/plain; charset=utf-8",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionEvent(protocol.MsgFileUpdateEvent, fu)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass9WatcherHasPathPrefix(b *testing.B) {
	root := "/Users/dev/workspace/kaji"
	paths := []string{
		"/Users/dev/workspace/kaji/packages/daemon/server/watcher.go",
		"/Users/dev/workspace/kaji",
		"/Users/dev/workspace/kaji-other/main.go",
		"/tmp/unrelated/file.txt",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = hasPathPrefix(paths[i&3], root)
	}
}

func sampleBenchCheckoutStatus(now time.Time) protocol.CheckoutStatus {
	mergeable := true
	return protocol.CheckoutStatus{
		Cwd:           "/Users/dev/workspace/kaji",
		IsGitRepo:     true,
		Branch:        "perf/pass9",
		BaseBranch:    "main",
		Upstream:      "origin/perf/pass9",
		Ahead:         3,
		Behind:        0,
		Dirty:         true,
		StagedCount:   1,
		ModifiedCount: 4,
		Untracked:     2,
		ChangedFiles:  7,
		Additions:     180,
		Deletions:     42,
		HeadSHA:       "0123456789abcdef0123456789abcdef01234567",
		HasOrigin:     true,
		Unmerged:      3,
		UpdatedAt:     now,
		Forge:         &protocol.ForgeInfo{ID: "github", Host: "github.com", RepoPath: "yldm-ai/kaji", WebURL: "https://github.com/yldm-ai/kaji", CLIInstalled: true},
		PullRequest: &protocol.PullRequestInfo{
			Number:           1140,
			Title:            "perf(daemon): pass 9 optimizations",
			State:            "open",
			URL:              "https://github.com/yldm-ai/kaji/pull/1140",
			HeadBranch:       "perf/pass9",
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
	}
}

func BenchmarkPass9WatcherStatusDedup(b *testing.B) {
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	st1 := sampleBenchCheckoutStatus(now)
	st2 := sampleBenchCheckoutStatus(now.Add(30 * time.Second))
	w := &workspaceWatcher{
		lastStatus: make(map[string]string),
	}
	if changed, _ := w.recordStatus(st1.Cwd, st1); !changed {
		b.Fatal("expected initial change")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if changed, _ := w.recordStatus(st2.Cwd, st2); changed {
			b.Fatal("expected unchanged")
		}
	}
}

func TestPass9WatcherAndEventParity(t *testing.T) {
	// Verify hasPathPrefix matches filepath.Rel across edge cases.
	cases := [][2]string{
		{"/a/b/c", "/a/b"},
		{"/a/b", "/a/b"},
		{"/a/bc", "/a/b"},
		{"/a/b/c", "/"},
		{"/", "/"},
		{"/a/b/../c", "/a/b"},
		{"/a/b//c", "/a/b"},
		{"/a/b/c/", "/a/b"},
		{"/x/y", "/a/b"},
	}
	for _, tc := range cases {
		got := hasPathPrefix(tc[0], tc[1])
		rel, err := filepath.Rel(tc[1], tc[0])
		want := err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
		if got != want {
			t.Errorf("hasPathPrefix(%q, %q) = %v, want %v", tc[0], tc[1], got, want)
		}
	}

	// Verify recordStatus deduplicates identical snapshots ignoring UpdatedAt and detects field mutations.
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	st1 := sampleBenchCheckoutStatus(now)
	st2 := sampleBenchCheckoutStatus(now.Add(time.Minute))
	w := &workspaceWatcher{lastStatus: make(map[string]string), lastStatusSnap: make(map[string]protocol.CheckoutStatus)}
	if changed, _ := w.recordStatus(st1.Cwd, st1); !changed {
		t.Fatal("first status must be marked changed")
	}
	if changed, _ := w.recordStatus(st2.Cwd, st2); changed {
		t.Fatal("identical status with newer UpdatedAt must be deduplicated")
	}
	st3 := sampleBenchCheckoutStatus(now.Add(2 * time.Minute))
	st3.PullRequest.Checks[0].Conclusion = "failure"
	if changed, _ := w.recordStatus(st3.Cwd, st3); !changed {
		t.Fatal("check conclusion change must be detected")
	}
	// Mutating st3 after recording must not corrupt cached snapshot.
	st3.PullRequest.Checks[0].Conclusion = "mutated"
	st4 := sampleBenchCheckoutStatus(now.Add(3 * time.Minute))
	st4.PullRequest.Checks[0].Conclusion = "failure"
	if changed, _ := w.recordStatus(st4.Cwd, st4); changed {
		t.Fatal("cached snapshot was aliased by caller mutation")
	}

	// Verify fast encoders match encoding/json byte-for-byte.
	exit := 1
	ti := protocol.TerminalInfo{
		ID: "t1", WorkspaceID: "w1", Title: "bash <1>&\"2\"", Cwd: "/repo", Shell: "/bin/bash",
		Rows: 24, Cols: 80, Slot: 3, Active: true, Busy: true, ExitCode: &exit,
		CreatedAt: now, Activity: &protocol.TerminalActivity{State: "working", AttentionReason: "needs_input", ChangedAt: 123},
		CommandRunning: true, ProfileID: "p1", Named: true,
	}
	gotTI, err := jsonv2.Marshal(&ti, wireJSONOpts)
	wantTI, _ := json.Marshal(&ti)
	if err != nil || !bytes.Equal(gotTI, wantTI) {
		t.Fatalf("TerminalInfo JSON mismatch (err=%v):\n got: %s\nwant: %s", err, gotTI, wantTI)
	}
	fu := protocol.FileUpdatePayload{
		SubscriptionID: "sub-9",
		Version:        protocol.FileVersion{Status: protocol.FileVersionReady, Cwd: "/repo", Path: "a<b&c>.go", Size: 99, ModifiedAt: "2026-12-27T11:00:00Z", Revision: "r1", Kind: "text", MimeType: "text/plain"},
	}
	gotFU, err := jsonv2.Marshal(&fu, wireJSONOpts)
	wantFU, _ := json.Marshal(&fu)
	if err != nil || !bytes.Equal(gotFU, wantFU) {
		t.Fatalf("FileUpdatePayload JSON mismatch (err=%v):\n got: %s\nwant: %s", err, gotFU, wantFU)
	}
}
