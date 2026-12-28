//go:build !js

package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func samplePass10Workspace(now time.Time) protocol.Workspace {
	st := sampleBenchCheckoutStatus(now)
	commentAt := now.Add(-5 * time.Minute)
	return protocol.Workspace{
		ID:               "ws-pass10-1",
		ProjectID:        "proj-pass10-1",
		Title:            "perf/pass10-daemon-protocol-client-cli",
		TitleSource:      protocol.TitleSourceAuto,
		Cwd:              "/Users/dev/workspace/kaji/.worktrees/perf-pass10",
		Kind:             protocol.WorkspaceKindWorktree,
		Branch:           "perf/pass10",
		BaseBranch:       "main",
		Pinned:           true,
		LabelIDs:         []string{"lbl-perf", "lbl-daemon"},
		BoardStatus:      protocol.BoardInProgress,
		Env:              map[string]string{"KAJI_ENV": "dev", "GOFLAGS": "-trimpath"},
		CheckoutStatus:   &st,
		ActiveSessionIDs: []string{"se-1", "se-2"},
		Sequence:         42,
		CreatedAt:        now.Add(-2 * time.Hour),
		UpdatedAt:        now,
		OriginalWorkDir:  "/Users/dev/workspace/kaji",
		WorktreePort:     41234,
		Comment:          "Benchmarking pass 10 server/client codecs",
		CommentUpdatedAt: &commentAt,
		CreatedBy:        protocol.ProvenanceCLI,
		Color:            "blue",
	}
}

func samplePass10Project(now time.Time) protocol.Project {
	return protocol.Project{
		ID:                 "proj-pass10-1",
		Name:               "kaji",
		Path:               "/Users/dev/workspace/kaji",
		IsGitRepo:          true,
		DefaultBranch:      "main",
		RemoteURL:          "git@github.com:yldm-ai/kaji.git",
		IconColor:          "indigo",
		WorktreeSetup:      "go mod download",
		Sequence:           17,
		CreatedAt:          now.Add(-24 * time.Hour),
		UpdatedAt:          now,
		AllowedSetupHashes: []string{"sha256:abcdef0123456789"},
		SharedPaths:        []string{"node_modules", ".venv"},
		ShipMode:           protocol.ShipBranchPR,
	}
}

func BenchmarkPass10MarshalEvent_WorkspaceUpdate(b *testing.B) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	ws := samplePass10Workspace(now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionEvent(protocol.MsgWorkspaceUpdateEvent, ws)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass10MarshalEvent_ProjectUpdate(b *testing.B) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	proj := samplePass10Project(now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionEvent(protocol.MsgProjectUpdateEvent, proj)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass10MarshalReply_CheckoutStatus(b *testing.B) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	st := sampleBenchCheckoutStatus(now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := marshalSessionReply(protocol.MsgCheckoutStatusResp, "req-42", "", "", true, st)
		if err != nil || len(out) == 0 {
			b.Fatal(err)
		}
	}
}

func TestPass10ServerFastEncodersExactJSON(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 0, 0, 123456000, time.UTC)
	ws := samplePass10Workspace(now)
	proj := samplePass10Project(now)
	st := sampleBenchCheckoutStatus(now)
	ev := protocol.CheckoutStatusEvent{Cwd: st.Cwd, Status: st}

	checkEvent := func(name, eventType string, data any) {
		t.Helper()
		got, err := marshalSessionEvent(eventType, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wantPayload, err := json.Marshal(protocol.SessionMessage{Type: eventType, Data: mustMarshalRaw(t, data)})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: wantPayload})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s mismatch:\n got %s\nwant %s", name, got, want)
		}
	}
	checkEvent("WorkspaceUpdate", protocol.MsgWorkspaceUpdateEvent, ws)
	checkEvent("ProjectUpdate", protocol.MsgProjectUpdateEvent, proj)
	checkEvent("CheckoutStatusEvent", protocol.MsgCheckoutStatusEvent, ev)
	checkEvent("CheckoutStatus", protocol.MsgCheckoutStatusResp, st)
}

func mustMarshalRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
