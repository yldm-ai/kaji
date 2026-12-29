package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMonthsSince(t *testing.T) {
	months := protocol.UsageHistoryMonths(time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	at := func(s string) *time.Time {
		v, err := time.Parse(time.DateTime, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	for name, tc := range map[string]struct {
		since *time.Time
		first string
		n     int
	}{
		"nothing recorded": {nil, "2026-12-01", 1},
		"this month":       {at("2026-12-26 10:00:00"), "2026-12-01", 1},
		"start of a month": {at("2026-10-01 00:00:00"), "2026-10-01", 3},
		"another year":     {at("2025-11-30 23:59:59"), "2025-11-01", 14},
		"before all":       {at("2001-01-01 00:00:00"), months[0].Format(time.DateOnly), len(months)},
	} {
		got := monthsSince(months, tc.since)
		if len(got) != tc.n || got[0].Format(time.DateOnly) != tc.first {
			t.Errorf("%s: %d months from %s, want %d from %s", name, len(got), got[0].Format(time.DateOnly), tc.n, tc.first)
		}
	}
}
