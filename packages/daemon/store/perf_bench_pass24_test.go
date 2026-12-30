//go:build !js

package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass24StoreSessionUsageSummary_100(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC()
	providers := []string{"claude", "codex", "gemini", "opencode"}
	for i := range 100 {
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%03d", i),
			WorkspaceID: fmt.Sprintf("ws-%02d", i%10),
			Provider:    providers[i%len(providers)],
			Title:       fmt.Sprintf("Session %d", i),
			Cwd:         "/tmp/repo",
			Usage: &protocol.SessionUsage{
				InputTokens:  1000 * (i + 1),
				OutputTokens: 500 * (i + 1),
				TotalCostUSD: 0.05 * float64(i+1),
				CostUnknown:  i%17 == 0,
			},
			Labels:    map[string]string{"env": "bench", "track": "270"},
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		sum, err := st.SessionUsageSummary()
		if err != nil || len(sum) != 4 {
			b.Fatalf("sum=%v err=%v", sum, err)
		}
	}
}

func TestPass24SessionUsageSummaryParityAndInvalidation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Now().UTC()

	checkParity := func() {
		t.Helper()
		got, err := st.SessionUsageSummary()
		if err != nil {
			t.Fatalf("SessionUsageSummary: %v", err)
		}
		list, err := st.ListSessions("", true)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		want := make(map[string]SessionUsageSummary)
		for i := range list {
			a := &list[i]
			agg := want[a.Provider]
			agg.Sessions++
			if a.Usage != nil {
				agg.CostUSD += a.Usage.TotalCostUSD
				agg.CostUnknown = agg.CostUnknown || a.Usage.CostUnknown
			}
			agg.CostUnknown = agg.CostUnknown || (a.Limits != nil && a.Limits.CostUnknown)
			want[a.Provider] = agg
		}
		if len(got) != len(want) {
			t.Fatalf("len mismatch: got=%+v want=%+v", got, want)
		}
		for k, w := range want {
			g := got[k]
			if g.Sessions != w.Sessions || g.CostUnknown != w.CostUnknown || (g.CostUSD-w.CostUSD) > 1e-9 || (w.CostUSD-g.CostUSD) > 1e-9 {
				t.Fatalf("provider %s mismatch: got=%+v want=%+v", k, g, w)
			}
		}
	}

	checkParity()
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID: "s1", WorkspaceID: "w1", Provider: "claude",
		Usage: &protocol.SessionUsage{TotalCostUSD: 1.25}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	checkParity()
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID: "s2", WorkspaceID: "w1", Provider: "claude", Archived: true,
		Usage: &protocol.SessionUsage{TotalCostUSD: 2.50, CostUnknown: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	checkParity()
	if _, err := st.SaveSession(protocol.SessionSnapshot{
		ID: "s3", WorkspaceID: "w2", Provider: "codex",
		Limits: &protocol.SessionLimits{CostUnknown: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	checkParity()
	if err := st.DeleteSession("s2"); err != nil {
		t.Fatal(err)
	}
	checkParity()
}
