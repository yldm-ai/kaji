//go:build !js

package office

import (
	"fmt"
	"testing"
	"time"

	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkSummarizeOffice_500Items(b *testing.B) {
	now := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	items, bots, _ := seedStudioItems(500, now)
	// Add charges and a replaced stopped attempt to exercise all paths.
	for i := range items {
		if i%4 == 0 && items[i].Studio != nil {
			items[i].Studio.Charges = []protocol.StudioCharge{{At: now.Add(-time.Hour), USD: 0.25}}
		}
		if i == 10 && items[i].Studio != nil {
			items[i].Studio.Phase = "stopped"
			items[i].Status = protocol.BotItemNeedsYou
		}
		if i == 11 && items[i].Studio != nil {
			items[i].Studio.Previous = items[10].ID
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink officeSummary
	for range b.N {
		sink = summarizeOffice(items, bots, now)
	}
	if sink.staff == 0 {
		b.Fatal("expected staff")
	}
}

func BenchmarkSwarmWingsAndCrews_64Tasks(b *testing.B) {
	groups := []string{"backend", "frontend", "infra", "qa", "docs", "perf", "security", "data"}
	statuses := []string{"running", "blocked", "integrated", "queued"}
	hires := make([]protocol.StudioHire, 64)
	tasks := make([]protocol.StudioTask, 64)
	for i := range 64 {
		g := groups[i%len(groups)]
		name := fmt.Sprintf("Worker %d", i)
		if i%4 == 0 {
			name = fmt.Sprintf("#%02d", i+1)
		}
		hires[i] = protocol.StudioHire{
			EmployeeID: fmt.Sprintf("emp-%03d", i),
			Name:       name,
			Role:       g + "-eng",
			Group:      g,
			SessionID:  fmt.Sprintf("se-%03d", i),
		}
		tasks[i] = protocol.StudioTask{
			EmployeeID: hires[i].EmployeeID,
			SessionID:  hires[i].SessionID,
			Status:     statuses[i%len(statuses)],
		}
	}
	it := protocol.BotItem{
		ID:     "mission-1",
		Number: 7,
		Studio: &protocol.StudioMission{
			NativeSwarm: true,
			Level:       1,
			Hires:       hires,
			Tasks:       tasks,
		},
	}
	title := func(r companydata.StudioRoom) string { return r.ID }
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		wings := swarmWings(it.Studio, len(hires))
		if len(wings) == 0 {
			b.Fatal("expected wings")
		}
		for _, w := range wings {
			crews := wingCrews(it, w, title)
			if crews == nil {
				b.Fatal("expected crews")
			}
		}
	}
}
