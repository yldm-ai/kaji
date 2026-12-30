//go:build !js

package hub

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func setupBenchFleet(tb testing.TB, n int) (*Fleet, *store.Store, protocol.FleetSync) {
	tb.Helper()
	st, err := store.Open(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	nowMs := time.Now().UnixMilli()
	members := make([]protocol.FleetMember, 0, n+1)
	members = append(members, protocol.FleetMember{
		ServerID: "srv-local",
		Name:     "Local Box",
		JoinedAt: nowMs,
	})
	if err := st.MergeFleetMember(members[0]); err != nil {
		tb.Fatal(err)
	}
	for i := range n {
		sid := fmt.Sprintf("srv-%03d", i)
		url := fmt.Sprintf("ws://10.0.0.%d:17000/ws", (i%200)+10)
		_, err := st.SaveConnectedHost(protocol.ConnectedHost{
			ID:        fmt.Sprintf("host-%03d", i),
			Name:      fmt.Sprintf("Node %03d", i),
			URL:       url,
			ServerID:  sid,
			Disabled:  true, // keep links from dialing during benchmark
			FromFleet: i%2 == 0,
		})
		if err != nil {
			tb.Fatal(err)
		}
		m := protocol.FleetMember{
			ServerID:  sid,
			Name:      fmt.Sprintf("Node %03d", i),
			Addresses: []string{url},
			JoinedAt:  nowMs,
		}
		if err := st.MergeFleetMember(m); err != nil {
			tb.Fatal(err)
		}
		members = append(members, m)
	}

	lm := NewLinkManager(st, "srv-local", nil)
	lm.Sync()
	tb.Cleanup(lm.Close)

	f := NewFleet(FleetConfig{
		Store:    st,
		Links:    lm,
		ServerID: "srv-local",
		Name:     "Local Box",
		Enabled:  func() bool { return true },
		SelfAddresses: func(context.Context, protocol.ConnectedHost) []string {
			return []string{"ws://10.0.0.1:17000/ws"}
		},
		ShareAddress: func(_ context.Context, h protocol.ConnectedHost) string {
			return h.URL
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	tb.Cleanup(f.Close)

	syncMsg := protocol.FleetSync{
		ServerID: "srv-000",
		Members:  members,
	}
	return f, st, syncMsg
}

func BenchmarkFleetApply_SteadyState_100Members(b *testing.B) {
	f, _, syncMsg := setupBenchFleet(b, 100)
	// Warm up once so steady-state gossip is measured.
	if err := f.apply(syncMsg); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := f.apply(syncMsg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFleetMembers_100Hosts(b *testing.B) {
	f, _, _ := setupBenchFleet(b, 100)
	ctx := context.Background()
	if _, err := f.members(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, err := f.members(ctx)
		if err != nil || len(out) < 100 {
			b.Fatalf("len=%d err=%v", len(out), err)
		}
	}
}

func TestPass8FleetSteadyStateAndUpdates(t *testing.T) {
	f, st, syncMsg := setupBenchFleet(t, 12)
	ctx := context.Background()

	// Initial members call populates any missing timestamps.
	m1, err := f.members(ctx)
	if err != nil || len(m1) != 13 {
		t.Fatalf("members=%d err=%v", len(m1), err)
	}

	// Steady-state apply keeps everything intact.
	if err := f.apply(syncMsg); err != nil {
		t.Fatal(err)
	}

	// Learn a brand-new host (with duplicate entry in same FleetSync to test no panic).
	nowMs := time.Now().UnixMilli() + 1000
	newMember := protocol.FleetMember{
		ServerID:  "srv-new",
		Name:      "Fresh Node",
		Addresses: []string{"ws://10.0.1.99:17000/ws"},
		JoinedAt:  nowMs,
	}
	if err := f.apply(protocol.FleetSync{
		ServerID: "srv-000",
		Members:  []protocol.FleetMember{syncMsg.Members[1], newMember, newMember},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err := st.ListConnectedHosts()
	if err != nil {
		t.Fatal(err)
	}
	foundNew := false
	for _, h := range hosts {
		if h.ServerID == "srv-new" && h.FromFleet {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatal("expected srv-new to be learned and saved")
	}

	// Mark srv-new as removed; apply must delete its connected host.
	if err := f.apply(protocol.FleetSync{
		ServerID: "srv-000",
		Members: []protocol.FleetMember{
			syncMsg.Members[1],
			{ServerID: "srv-new", JoinedAt: nowMs, RemovedAt: nowMs + 10},
		},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err = st.ListConnectedHosts()
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if h.ServerID == "srv-new" {
			t.Fatal("expected removed srv-new to be deleted from connected hosts")
		}
	}

	// A removed sender must not be able to remove another member.
	if err := f.apply(protocol.FleetSync{
		ServerID: "srv-000",
		Members: []protocol.FleetMember{
			{ServerID: "srv-000", JoinedAt: nowMs, RemovedAt: nowMs + 100},
			{ServerID: "srv-001", JoinedAt: nowMs, RemovedAt: nowMs + 200},
		},
	}); err != nil {
		t.Fatal(err)
	}
	known, err := st.FleetMembers()
	if err != nil {
		t.Fatal(err)
	}
	if !known["srv-000"].Left() {
		t.Fatal("expected srv-000 to be marked left")
	}
	if known["srv-001"].Left() {
		t.Fatal("removed sender must not mark srv-001 as left")
	}

	// fleetName truncation on multibyte UTF-8.
	longUTF8 := "  " + strings.Repeat("日", fleetMaxName+15) + "  "
	if got := fleetName(longUTF8); len([]rune(got)) != fleetMaxName {
		t.Fatalf("fleetName runes=%d want %d", len([]rune(got)), fleetMaxName)
	}
}
