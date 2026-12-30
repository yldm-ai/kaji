//go:build !js

package client_test

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestUsageHistoryRangeEndsWithItsLastDay asks for two days of last week: what was used since belongs to neither.
func TestUsageHistoryRangeEndsWithItsLastDay(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	y, m, d := now.Date()
	noon := func(ago int) time.Time { return time.Date(y, m, d-ago, 12, 0, 0, 0, now.Location()) }
	for id, r := range map[string]struct{ ago, tokens int }{"before": {8, 1}, "first": {7, 10}, "last": {6, 100}, "after": {5, 1000}, "yesterday": {1, 10000}} {
		if err := st.SaveUsageRecord(store.UsageRecord{TurnID: id, SessionID: "s", Provider: "codex", EndedAt: noon(r.ago), Usage: protocol.SessionUsage{InputTokens: r.tokens}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	daemon, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	cl := client.New(client.Options{URL: daemon.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	for _, c := range []struct {
		name     string
		from, to int
		tokens   []int64
	}{
		{"two days of last week", 7, 6, []int64{10, 100}},
		{"until today", 6, 0, []int64{100, 1000, 10000}},
		{"a day without any", 4, 4, nil},
	} {
		days, err := protocol.UsageHistoryRange(noon(c.from), noon(c.to))
		if err != nil {
			t.Fatal(err)
		}
		h, err := cl.UsageHistoryRange(t.Context(), days)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range h.Rows {
			got = append(got, r.InputTokens)
		}
		if len(got) != len(c.tokens) {
			t.Errorf("%s: %v, want %v", c.name, got, c.tokens)
			continue
		}
		for i := range got {
			if got[i] != c.tokens[i] {
				t.Errorf("%s: %v, want %v", c.name, got, c.tokens)
				break
			}
		}
	}
	longest, err := protocol.UsageHistoryRange(noon(protocol.MaxUsageHistoryPeriods-2), noon(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UsageHistoryRange(t.Context(), longest); err != nil {
		t.Errorf("the longest range of %d days: %v", len(longest), err)
	}
}
