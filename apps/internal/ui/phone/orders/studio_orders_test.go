//go:build !js

package orders

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGroupOrdersSortsAndMovesAReplacedAttempt(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	items := []protocol.BotItem{
		{ID: "need-1", Status: protocol.BotItemNeedsYou, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "need-2", Status: protocol.BotItemNeedsYou, UpdatedAt: now.Add(time.Minute), Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "work-1", Status: protocol.BotItemInProgress, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building"}},
		{ID: "stop-replaced", Status: protocol.BotItemNeedsYou, UpdatedAt: now.Add(-2 * time.Minute), Studio: &protocol.StudioMission{Phase: "stopped"}},
		{ID: "retry", Status: protocol.BotItemInProgress, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building", Previous: "stop-replaced"}},
		{ID: "stop-live", Status: protocol.BotItemNeedsYou, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "stopped"}},
		{ID: "q-1", Status: protocol.BotItemWaiting, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "queued"}},
		{ID: "q-2", Status: protocol.BotItemWaiting, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "queued"}},
		{ID: "acc-old", Status: protocol.BotItemClosed, UpdatedAt: now.Add(-time.Hour), Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "acc-new", Status: protocol.BotItemClosed, UpdatedAt: now.Add(-time.Minute), Studio: &protocol.StudioMission{Phase: "review"}},
		{ID: "cls-new", Status: protocol.BotItemClosed, UpdatedAt: now.Add(-time.Minute), Studio: &protocol.StudioMission{Phase: "cancelled"}},
	}
	g := groupOrders(items)
	if len(g[ordersNeedYou]) != 2 || g[ordersNeedYou][0].ID != "need-2" || g[ordersNeedYou][1].ID != "need-1" {
		t.Fatalf("needYou = %+v", g[ordersNeedYou])
	}
	if len(g[ordersQueued]) != 2 || g[ordersQueued][0].ID != "q-2" || g[ordersQueued][1].ID != "q-1" {
		t.Fatalf("queued = %+v", g[ordersQueued])
	}
	if len(g[ordersStopped]) != 1 || g[ordersStopped][0].ID != "stop-live" {
		t.Fatalf("stopped = %+v", g[ordersStopped])
	}
	if len(g[ordersAccepted]) != 2 || g[ordersAccepted][0].ID != "acc-new" || g[ordersAccepted][1].ID != "acc-old" {
		t.Fatalf("accepted = %+v", g[ordersAccepted])
	}
	if len(g[ordersClosed]) != 2 || g[ordersClosed][0].ID != "cls-new" || g[ordersClosed][1].ID != "stop-replaced" {
		t.Fatalf("closed = %+v", g[ordersClosed])
	}
}
