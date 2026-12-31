//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTurnsAreRecordedInTheUsageHistory(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{})
	history := func() protocol.UsageHistoryRow {
		t.Helper()
		h, err := mgr.store.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
		if err != nil || len(h.Rows) != 1 {
			t.Fatalf("history = %+v, %v, want one row", h, err)
		}
		row := h.Rows[0]
		row.Start = time.Time{}
		return row
	}
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "cost:0.25,0.5"})
	want := protocol.UsageHistoryRow{Provider: "limit-test", Workdir: ag.Cwd, Turns: 1, InputTokens: 100, OutputTokens: 50, CostUSD: 0.5}
	if got := history(); got != want {
		t.Fatalf("after the first turn: %+v, want %+v", got, want)
	}
	// The provider's cost counter goes on, so only what it grew by counts.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:0.75"})
	waitTurnFinished(t, mgr, ag.ID)
	want.Turns, want.InputTokens, want.OutputTokens, want.CostUSD = 2, 200, 100, 0.75
	if got := history(); got != want {
		t.Fatalf("after the second turn: %+v, want %+v", got, want)
	}
	// A stopped turn returns no usage, and counts with what it reported while it ran.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1 hang"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if snap, _ := mgr.Get(ag.ID); snap.Usage != nil && snap.Usage.TotalCostUSD == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn never reported its usage")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	want.Turns, want.InputTokens, want.OutputTokens, want.CostUSD = 3, 300, 150, 1
	if got := history(); got != want {
		t.Fatalf("after the stopped turn: %+v, want %+v", got, want)
	}
	if err := mgr.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	if got := history(); got != want {
		t.Fatalf("after deleting the session: %+v, want %+v", got, want)
	}
}

// costKeepingProvider reports a cost that belongs to its session and goes on in a new process, as Pi and Muse do.
type costKeepingProvider struct{ *turnLimitProvider }

func (costKeepingProvider) KeepsSessionCost() bool { return true }

func (p costKeepingProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.turnLimitProvider.RunTurn(ctx, req, sink)
	res.Persistence = &protocol.SessionPersistenceHandle{Provider: p.ID(), ProviderSessionID: "s1"}
	return res, err
}

// resumingProvider also resumes its session, but counts the cost of each process from zero.
type resumingProvider struct{ costKeepingProvider }

func (resumingProvider) KeepsSessionCost() bool { return false }

func TestFirstTurnAfterARestartCostsOnlyWhatItUsed(t *testing.T) {
	kept := costKeepingProvider{&turnLimitProvider{}}
	for name, tc := range map[string]struct {
		prov providers.Provider
		next string
		want float64
	}{
		"the counter goes on":     {kept, "cost:2.25", 2.25},
		"the counter starts over": {resumingProvider{kept}, "cost:3", 5},
	} {
		t.Run(name, func(t *testing.T) {
			mgr, st := newRewindTestManager(t, tc.prov)
			ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "cost:2"})
			reg := providers.NewRegistry(protocol.DaemonConfig{})
			reg.Register(tc.prov)
			mgr, err := NewManager(st, reg)
			if err != nil {
				t.Fatal(err)
			}
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: tc.next})
			waitTurnFinished(t, mgr, ag.ID)
			h, err := st.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
			if err != nil || len(h.Rows) != 1 {
				t.Fatalf("history = %+v, %v, want one row", h, err)
			}
			if got := h.Rows[0]; got.Turns != 2 || got.CostUSD != tc.want {
				t.Fatalf("%d turns cost %v, want 2 turns for %v", got.Turns, got.CostUSD, tc.want)
			}
		})
	}
}

// addingProvider knows only what a turn or a compaction costs itself, and adds it to where the session's counter stands.
type addingProvider struct{ *turnLimitProvider }

func (addingProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsCompaction: true}
}

func (addingProvider) add(cost float64, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	u := protocol.SessionUsage{InputTokens: 100, OutputTokens: 50, TotalCostUSD: req.CostSoFar + cost}
	sink.OnUsage(u)
	return providers.TurnResult{LastText: "done", Usage: &u, Persistence: &protocol.SessionPersistenceHandle{Provider: "limit-test", ProviderSessionID: "s1"}}, nil
}

func (p addingProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	return p.add(1, req, sink)
}

func (p addingProvider) Compact(_ context.Context, req providers.CompactRequest, sink providers.EventSink) (providers.TurnResult, error) {
	return p.add(1.5, req.TurnRequest, sink)
}

func TestACompactionAddsItsCost(t *testing.T) {
	mgr, st := newRewindTestManager(t, addingProvider{&turnLimitProvider{}})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "go"})
	if resp, err := mgr.Compact(protocol.SessionCompactRequest{SessionID: ag.ID}); err != nil || resp.Unsupported {
		t.Fatalf("compact = %+v, %v", resp, err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	h, err := st.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
	if err != nil || len(h.Rows) != 1 || h.Rows[0].CostUSD != 2.5 {
		t.Fatalf("history = %+v, %v, want a cost of 2.5", h.Rows, err)
	}
}
