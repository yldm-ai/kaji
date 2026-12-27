//go:build !js

package cloud

import (
	"fmt"
	"io"
	"log/slog"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type countingSpendStore struct {
	*world
	spendCalls atomic.Int64
}

func (c *countingSpendStore) ListCloudSpend(since time.Time) ([]store.CloudSpend, error) {
	c.spendCalls.Add(1)
	return c.world.ListCloudSpend(since)
}

func newPass8CloudBenchManager(nNodes, nSpans int) (*Manager, *countingSpendStore) {
	w := newWorld()
	w.secrets[credentialsKey("aws")] = `{"accessKeyId":"a","secretAccessKey":"b"}`
	w.secrets[credentialsKey("gcp")] = `{"serviceAccount":"{}"}`
	daily := 100.0
	cfg := map[string]protocol.CloudProviderConfig{
		"aws": {DailyBudgetUSD: &daily},
		"gcp": {DailyBudgetUSD: &daily},
	}
	pool := protocol.CloudPool{
		Enabled: true,
		Clouds: []protocol.CloudPoolCloud{
			{Provider: "aws", Covered: true, Region: "us-west-2", DefaultType: "c7g.xlarge", Types: map[string]float64{"c7g.xlarge": 0.145}, DailyCapUSD: 50, HourlyCapUSD: 10},
			{Provider: "gcp", Covered: true, Region: "us-central1", DefaultType: "e2-medium", Types: map[string]float64{"e2-medium": 0.04}, DiskGBMonthUSD: 0.1, DailyCapUSD: 50, HourlyCapUSD: 10},
		},
		HourlyCapUSD: 10,
		DiskGB:       50,
	}
	now := time.Now().UTC()
	today := now.Truncate(day)
	providers := []string{"aws", "gcp", "azure"}
	for i := range nSpans {
		start := today.Add(time.Duration(i%10) * time.Minute)
		end := start.Add(30 * time.Minute)
		w.rates = append(w.rates, store.CloudSpend{
			NodeID:    fmt.Sprintf("n-%03d", i),
			Provider:  providers[i%len(providers)],
			Start:     start,
			End:       end,
			HourlyUSD: 0.25,
		})
	}
	cs := &countingSpendStore{world: w}
	m := NewManager(Options{
		Store:    cs,
		Secrets:  w,
		Hosts:    w,
		Config:   func() map[string]protocol.CloudProviderConfig { return cfg },
		Pool:     func() protocol.CloudPool { return pool },
		Dir:      "/tmp/unused",
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnChange: func() {},
	})
	base := today.Add(time.Minute)
	for i := range nNodes {
		id := fmt.Sprintf("%012x", i)
		prov := providers[i%len(providers)]
		m.nodes[id] = &node{
			rec: store.CloudNodeRecord{
				RequestedAt: base,
				Node: protocol.CloudNode{
					ID:        id,
					HostID:    hostID(id),
					Phase:     protocol.CloudNodeReady,
					Pool:      prov == "aws" && i%2 == 0,
					CreatedAt: base.Add(time.Duration(nNodes-i) * time.Second),
					Spec:      protocol.CloudNodeSpec{Provider: prov, DiskGB: 50, Name: fmt.Sprintf("node-%03d", i)},
					Price:     protocol.CloudPrice{Known: true, Hourly: 0.20, Currency: usd},
				},
			},
		}
	}
	return m, cs
}

func BenchmarkPass8ManagerStatus_100Nodes_200Spans(b *testing.B) {
	m, _ := newPass8CloudBenchManager(100, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st, err := m.Status()
		if err != nil || len(st.Nodes) != 100 || len(st.Providers) != len(catalog) {
			b.Fatalf("nodes=%d err=%v", len(st.Nodes), err)
		}
	}
}

func BenchmarkPass8ManagerBudgets_100Nodes_200Spans(b *testing.B) {
	m, _ := newPass8CloudBenchManager(100, 200)
	now := time.Now().UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bs := m.Budgets(now)
		if len(bs) == 0 {
			b.Fatal("empty budgets")
		}
	}
}

func TestPass8CloudBudgetBatchParityAndSingleQuery(t *testing.T) {
	m, cs := newPass8CloudBenchManager(30, 60)
	now := time.Now().UTC()

	// Verify Status() issues exactly 1 ListCloudSpend query.
	cs.spendCalls.Store(0)
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	if calls := cs.spendCalls.Load(); calls != 1 {
		t.Fatalf("Status() issued %d ListCloudSpend calls, want 1", calls)
	}

	// Verify Budgets() issues exactly 1 ListCloudSpend query and matches per-provider budgetStatus.
	cs.spendCalls.Store(0)
	got := m.Budgets(now)
	if calls := cs.spendCalls.Load(); calls != 1 {
		t.Fatalf("Budgets() issued %d ListCloudSpend calls, want 1", calls)
	}
	gotByProv := map[string]*protocol.CloudBudget{}
	for _, h := range got {
		gotByProv[h.Provider] = h.Budget
	}
	cfg := m.o.Config()
	for _, e := range catalog {
		m.mu.Lock()
		want := m.budgetStatus(e.ID, cfg[e.ID], now)
		m.mu.Unlock()
		gb := gotByProv[e.ID]
		active := want != nil && (want.SpentUSD > 0 || want.ReservedUSD > 0 || want.Uncounted > 0)
		if !active {
			if gb != nil {
				t.Fatalf("provider %s unexpected budget %+v", e.ID, gb)
			}
			continue
		}
		if gb == nil {
			t.Fatalf("provider %s missing budget", e.ID)
		}
		if math.Abs(gb.SpentUSD-want.SpentUSD) > 1e-9 ||
			math.Abs(gb.HourlyUSD-want.HourlyUSD) > 1e-9 ||
			math.Abs(gb.ReservedUSD-want.ReservedUSD) > 1e-9 ||
			gb.Uncounted != want.Uncounted ||
			!gb.ResetsAt.Equal(want.ResetsAt) {
			t.Fatalf("provider %s mismatch:\ngot:  %+v\nwant: %+v", e.ID, gb, want)
		}
	}
	if len(st.Providers) != len(catalog) {
		t.Fatalf("providers=%d", len(st.Providers))
	}
}
