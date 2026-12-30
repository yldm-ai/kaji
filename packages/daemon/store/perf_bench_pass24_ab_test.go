//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass24StoreListSwarmEvents_100(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	for i := range 100 {
		if err := st.AddSwarmEvent(protocol.SwarmEvent{
			SwarmID:         "sw-1",
			CallerSessionID: "se-lead",
			Kind:            protocol.SwarmEventKind("completed"),
			At:              now.Add(time.Duration(i) * time.Second),
			TaskID:          fmt.Sprintf("task-%03d", i),
			Title:           fmt.Sprintf("Task %d", i),
			Detail:          "Worker completed stage and reported status",
		}); err != nil {
			b.Fatal(err)
		}
	}
	req := protocol.SwarmEventsRequest{SwarmID: "sw-1", Limit: 100}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		evs, err := st.ListSwarmEvents(req)
		if err != nil || len(evs) != 100 {
			b.Fatalf("evs=%d err=%v", len(evs), err)
		}
	}
}

func BenchmarkPass24StoreListFinishSubscriptions_50(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	for i := range 50 {
		if err := st.SaveFinishSubscription(FinishSubscription{
			ID:              fmt.Sprintf("fs-%03d", i),
			CallerSessionID: "se-lead",
			ChildSessionID:  fmt.Sprintf("se-child-%03d", i),
			GroupID:         "sw-1",
			Branch:          fmt.Sprintf("feat/task-%03d", i),
			CreatedAt:       now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		subs, err := st.ListFinishSubscriptions()
		if err != nil || len(subs) != 50 {
			b.Fatalf("subs=%d err=%v", len(subs), err)
		}
	}
}
