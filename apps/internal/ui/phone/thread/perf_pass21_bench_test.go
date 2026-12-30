//go:build !js

package thread

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkFinishedOrders_300Items(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	items := make([]protocol.BotItem, 300)
	for i := range items {
		st := protocol.BotItemClosed
		if i%4 == 0 {
			st = protocol.BotItemInProgress
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("ord-%03d", i),
			BotID:     fmt.Sprintf("emp-%02d", i%5),
			Title:     fmt.Sprintf("Order %03d", i),
			Status:    st,
			UpdatedAt: now.Add(-time.Duration((i*31)%300) * time.Minute),
			Studio:    &protocol.StudioMission{Phase: "review", Lead: "Ken"},
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := finishedOrders(items, "emp-01", "ord-001")
		if len(got) == 0 {
			b.Fatal("expected finished orders")
		}
	}
}
