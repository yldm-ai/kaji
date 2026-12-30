//go:build !js

package orders

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkGroupOrders_300Items(b *testing.B) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	items := make([]protocol.BotItem, 300)
	phases := []string{"review", "building", "stopped", "queued", "cancelled", "returned"}
	statuses := []protocol.BotItemStatus{
		protocol.BotItemNeedsYou,
		protocol.BotItemInProgress,
		protocol.BotItemClosed,
		protocol.BotItemWaiting,
	}
	for i := range items {
		phase := phases[i%len(phases)]
		status := statuses[i%len(statuses)]
		if i%3 == 0 {
			status = protocol.BotItemClosed
		}
		items[i] = protocol.BotItem{
			ID:        fmt.Sprintf("ord-%03d", i),
			Title:     fmt.Sprintf("Order %03d", i),
			Status:    status,
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
			UpdatedAt: now.Add(-time.Duration((i*29)%300) * time.Minute),
			Studio: &protocol.StudioMission{
				Phase: phase,
				Lead:  "Mira",
				Room:  "engineering",
			},
		}
	}
	items[11].Studio.Previous = items[10].ID
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		g := groupOrders(items)
		if len(g[ordersAccepted])+len(g[ordersClosed]) == 0 {
			b.Fatal("expected grouped orders")
		}
	}
}
