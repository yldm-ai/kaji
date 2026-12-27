//go:build !js

package sessioncmd

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass9SwarmTaskReason(b *testing.B) {
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	nb := now.Add(45 * time.Second)
	t := protocol.SwarmTaskState{
		TaskID:    "task-1",
		Title:     "Optimize hot paths",
		State:     protocol.SwarmStateWaiting,
		Reason:    "Its worker failed and goes on after a pause.",
		NotBefore: &nb,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if swarmTaskReason(t, now) == "" {
			b.Fatal("empty")
		}
	}
}

func TestPass9SwarmTaskReasonParity(t *testing.T) {
	now := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	nb := now.Add(45 * time.Second)
	got := swarmTaskReason(protocol.SwarmTaskState{Reason: "Its worker failed.", NotBefore: &nb}, now)
	want := "Its worker failed; next try at " + nb.Local().Format("15:04:05") + " (in 45s)"
	if got != want {
		t.Fatalf("swarmTaskReason = %q, want %q", got, want)
	}
	gotEmpty := swarmTaskReason(protocol.SwarmTaskState{NotBefore: &nb}, now)
	wantEmpty := "next try at " + nb.Local().Format("15:04:05") + " (in 45s)"
	if gotEmpty != wantEmpty {
		t.Fatalf("swarmTaskReason(empty) = %q, want %q", gotEmpty, wantEmpty)
	}
}
