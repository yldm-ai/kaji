package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComputeUsagePace(t *testing.T) {
	reset := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	window := func(used float64) protocol.UsageMetric {
		return protocol.UsageMetric{ID: "five_hour", UsedPercent: used, ResetAt: reset.Format(time.RFC3339), DurationSeconds: 5 * 3600}
	}
	start := reset.Add(-5 * time.Hour)
	at := func(d time.Duration) time.Time { return start.Add(d) }

	// 60% used after 2h of a 5h window projects 150%: runs out after 3h20m.
	p := ComputeUsagePace(window(60), at(2*time.Hour), at(2*time.Hour))
	if p.Kind != UsagePaceRunsOut || !p.At.Equal(at(2*time.Hour+80*time.Minute)) {
		t.Fatalf("want runs out at +3h20m, got %+v", p)
	}
	if got := ComputeUsagePace(window(38), at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceTight {
		t.Fatalf("38%% after 2h projects 95%%: want tight, got %v", got)
	}
	if got := ComputeUsagePace(window(20), at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceOnTrack {
		t.Fatalf("want on track, got %v", got)
	}
	if got := ComputeUsagePace(window(100), at(time.Hour), at(time.Hour)).Kind; got != UsagePaceReached {
		t.Fatalf("want reached, got %v", got)
	}
	// Too little of the window elapsed to forecast (minimum is 1% of 5h = 3 minutes).
	if got := ComputeUsagePace(window(5), at(2*time.Minute), at(2*time.Minute)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown for an early sample, got %v", got)
	}
	// A passed reset expires the estimate.
	if got := ComputeUsagePace(window(60), at(2*time.Hour), reset.Add(time.Minute)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown after reset, got %v", got)
	}
	if got := ComputeUsagePace(window(60), time.Time{}, at(2*time.Hour)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown without a reading time, got %v", got)
	}
	noDuration := window(60)
	noDuration.DurationSeconds = 0
	if got := ComputeUsagePace(noDuration, at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown without a window length, got %v", got)
	}
}

func TestUsageWindowToneAndDefaultPins(t *testing.T) {
	m := protocol.UsageMetric{ID: "weekly", UsedPercent: 50}
	if UsageWindowTone(m, UsagePace{Kind: UsagePaceRunsOut}) != UsageToneDanger || UsageWindowTone(m, UsagePace{}) != UsageToneDefault {
		t.Fatal("unexpected tone for a 50% window")
	}
	if UsageWindowTone(protocol.UsageMetric{UsedPercent: 75}, UsagePace{}) != UsageToneWarning || UsageWindowTone(protocol.UsageMetric{UsedPercent: 95}, UsagePace{}) != UsageToneDanger {
		t.Fatal("unexpected threshold tones")
	}
	pins := defaultUsagePins([]protocol.UsageSnapshot{
		{Provider: "claude", Status: "ok", Metrics: []protocol.UsageMetric{
			{ID: "five_hour", UsedPercent: 10, Summary: true},
			{ID: "weekly_opus", UsedPercent: 3},
			{ID: "credits", Used: 4, Unit: "credits", Summary: true},
		}},
		{Provider: "codex", Status: "unavailable", Metrics: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 1, Summary: true}}},
	})
	if len(pins) != 1 || pins[0] != (UsagePin{Provider: "claude", WindowID: "five_hour"}) {
		t.Fatalf("unexpected default pins: %+v", pins)
	}
}

func TestKeptUsageStaysPinned(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	kept := protocol.UsageSnapshot{Provider: "claude", Status: "error", ErrorCode: protocol.UsageErrorRateLimited, Metrics: []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 97, ResetAt: "2026-12-02T11:59:00Z", Summary: true},
		{ID: "weekly", UsedPercent: 38, ResetAt: "2026-12-06T00:00:00Z", Summary: true},
	}}
	if pins := defaultUsagePins([]protocol.UsageSnapshot{kept}); len(pins) != 2 {
		t.Fatalf("a failed reading unpinned the windows it kept: %+v", pins)
	}
	if !UsageKept(kept) || UsageKept(protocol.UsageSnapshot{Status: "error", Metrics: []protocol.UsageMetric{{Label: "Sessions", Used: 1}}}) || UsageKept(protocol.UsageSnapshot{Status: "ok", Metrics: kept.Metrics}) {
		t.Fatal("only a failed reading that carries earlier windows is kept")
	}
	if !UsageWindowReset(kept.Metrics[0], now) || UsageWindowReset(kept.Metrics[1], now) || UsageWindowReset(protocol.UsageMetric{UsedPercent: 5}, now) {
		t.Fatal("a window has reset once its reset time has passed")
	}
}

// TestUsageCards joins the quotas of several computers: one account counts once, with the sessions of all of them, and another account of the same provider has a card of its own.
func TestUsageCards(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	claude := func(sessions int, used float64, reset, fetched time.Duration) protocol.UsageSnapshot {
		return protocol.UsageSnapshot{Provider: "claude", Label: "Claude", Status: "ok", Plan: "max", Sessions: sessions, InputTokens: 100, CostUSD: 1, FetchedAt: now.Add(fetched), Metrics: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: used, ResetAt: now.Add(reset).Format(time.RFC3339)}}}
	}
	history := func(provider string, sessions int) protocol.UsageSnapshot {
		return protocol.UsageSnapshot{Provider: provider, Status: "ok", Plan: protocol.UsagePlanLocalHistory, Sessions: sessions, Metrics: []protocol.UsageMetric{{Label: "Sessions", Unit: "sessions", Used: float64(sessions)}}}
	}
	cursor := protocol.UsageSnapshot{Provider: "cursor", Status: "ok", CostUSD: 12, AccountCost: true, Sessions: 1}
	remote := func(id string, status RemoteHostStatus) RemoteHost {
		return RemoteHost{ID: id, Name: id, ServerID: "kaji-" + id, Hub: true, Status: status}
	}
	s.RemoteSessions.Set(map[string]RemoteHost{"attic": remote("attic", RemoteOffline), "build": remote("build", RemoteOnline), "studio": remote("studio", RemoteOnline)})
	s.UsageSnapshots = core.NewSignalFunc(s.Scope, []protocol.UsageSnapshot(nil), nil)
	s.UsageSnapshots.Set([]protocol.UsageSnapshot{claude(2, 40, 3*time.Hour, -time.Minute), history("codex", 1), cursor})
	fleet := newUsageFleet(s.Scope, s)
	fleet.snapshots.Set(map[string][]protocol.UsageSnapshot{
		"attic":  {claude(50, 99, time.Hour, 0)},
		"build":  {claude(3, 45, 3*time.Hour+time.Minute, 0), history("codex", 4), cursor},
		"studio": {claude(5, 10, time.Hour, 0), {Provider: "codex", Status: "unavailable", Error: "no sign-in"}},
	})

	if got := fleet.Cards(); len(got) != 3 || got[0].Sessions != 2 || !got[0].Here || got[0].Hosts != nil {
		t.Errorf("the active computer has %+v", got)
	}
	fleet.Host.Set(UsageAllHosts)
	cards := map[string]UsageCard{}
	for _, c := range fleet.Cards() {
		cards[c.Key] = c
	}
	if len(cards) != 4 {
		t.Fatalf("cards %+v", cards)
	}
	if c := cards["claude"]; c.Sessions != 5 || c.InputTokens != 200 || c.CostUSD != 2 || c.Metrics[0].UsedPercent != 45 || len(c.Hosts) != 2 || !c.Here {
		t.Errorf("the shared account: %+v", c)
	}
	if c := cards["claude@studio"]; c.Sessions != 5 || c.Metrics[0].UsedPercent != 10 || c.Here {
		t.Errorf("the account of the studio: %+v", c)
	}
	if c := cards["codex"]; c.Sessions != 5 || c.Metrics[0].Used != 5 || c.Status != "ok" || c.Hosts != nil {
		t.Errorf("codex: %+v", c)
	}
	if c := cards["cursor"]; c.CostUSD != 12 || c.Sessions != 2 {
		t.Errorf("what the account was charged counts twice: %+v", c)
	}
	fleet.Host.Set("studio")
	if got := fleet.Cards(); len(got) != 2 || got[0].Key != "claude" || got[0].Here {
		t.Errorf("the studio has %+v", got)
	}
	s.RemoteSessions.Set(nil)
	fleet.Host.Set(UsageAllHosts)
	if host := fleet.Shown(); host != "" {
		t.Errorf("without another computer it shows %q", host)
	}
}

// TestUsageCardsWithAKeptReading has a computer whose last reading failed, so that it still shows the one before.
func TestUsageCardsWithAKeptReading(t *testing.T) {
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	window := func(id string, used float64, reset time.Duration) protocol.UsageMetric {
		return protocol.UsageMetric{ID: id, UsedPercent: used, ResetAt: now.Add(reset).Format(time.RFC3339)}
	}
	kept := protocol.UsageSnapshot{Provider: "claude", Status: "error", ErrorCode: protocol.UsageErrorRateLimited, Sessions: 2, FetchedAt: now.Add(-time.Hour), Metrics: []protocol.UsageMetric{window("five_hour", 80, -time.Minute), window("weekly", 30, 48*time.Hour)}}
	fresh := protocol.UsageSnapshot{Provider: "claude", Status: "ok", Plan: "max", Sessions: 3, FetchedAt: now, Metrics: []protocol.UsageMetric{window("five_hour", 5, 5*time.Hour), window("weekly", 31, 48*time.Hour)}}
	history := protocol.UsageSnapshot{Provider: "claude", Status: "ok", Plan: protocol.UsagePlanLocalHistory, Sessions: 4, FetchedAt: now, Metrics: []protocol.UsageMetric{{Label: "Sessions", Unit: "sessions", Used: 4}}}
	other := fresh
	other.Metrics = []protocol.UsageMetric{window("five_hour", 5, 5*time.Hour), window("weekly", 60, 90*time.Hour)}

	if !sameAccount(kept, fresh) || !sameAccount(fresh, kept) {
		t.Error("a window that began anew since the kept reading makes two accounts of one")
	}
	if sameAccount(kept, other) || sameAccount(other, kept) {
		t.Error("a weekly window that ends at another time is of another account")
	}
	for _, pair := range [][2]protocol.UsageSnapshot{{kept, history}, {history, kept}} {
		if got := joinUsage(pair[0], pair[1]); !UsageKept(got) || got.Sessions != 6 || got.Metrics[0].UsedPercent != 80 {
			t.Errorf("a history hides the kept quota: %+v", got)
		}
	}
	for _, pair := range [][2]protocol.UsageSnapshot{{kept, fresh}, {fresh, kept}} {
		if got := joinUsage(pair[0], pair[1]); got.Status != "ok" || got.Sessions != 5 || got.Metrics[0].UsedPercent != 5 {
			t.Errorf("a kept quota hides the one that was read: %+v", got)
		}
	}
}

func TestJoinHistories(t *testing.T) {
	early, late := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	row := protocol.UsageHistoryRow{Start: late, Turns: 1}
	got := joinHistories(map[string]protocol.UsageHistory{"": {Rows: []protocol.UsageHistoryRow{row}, Since: &late}, "build": {Rows: []protocol.UsageHistoryRow{row, row}, Since: &early}, "new": {}})
	if len(got.Rows) != 3 || got.Since != &early {
		t.Errorf("joined to %+v", got)
	}
	named := joinHistoriesWithNames(
		map[string]protocol.UsageHistory{"": {Rows: []protocol.UsageHistoryRow{row}}, "srv-b": {Rows: []protocol.UsageHistoryRow{row}}},
		map[string]string{"": "Laptop", "srv-b": "Build"},
	)
	if len(named.Rows) != 2 || named.Rows[0].ServerName != "Laptop" || named.Rows[1].ServerID != "srv-b" || named.Rows[1].ServerName != "Build" {
		t.Errorf("named joined = %+v", named.Rows)
	}
}
