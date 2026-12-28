package protocol

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestDayEnd(t *testing.T) {
	for _, tc := range []struct{ zone, at, end string }{
		{"Asia/Tokyo", "2026-12-28T05:00:00", "2026-12-29T00:00:00+09:00"},
		{"Asia/Tokyo", "2026-12-31T23:59:59", "2027-01-01T00:00:00+09:00"},
		// Summer time begins and ends within the day: 23 and 25 hours.
		{"Europe/Berlin", "2026-03-29T00:30:00", "2026-03-30T00:00:00+02:00"},
		{"Europe/Berlin", "2026-10-25T00:30:00", "2026-10-26T00:00:00+01:00"},
		// Here the change skips midnight, so the day begins at one.
		{"America/Santiago", "2026-09-05T12:00:00", "2026-09-06T01:00:00-03:00"},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		at, err := time.ParseInLocation("2006-01-02T15:04:05", tc.at, loc)
		if err != nil {
			t.Fatal(err)
		}
		end := DayEnd(at)
		if got := end.Format(time.RFC3339); got != tc.end {
			t.Errorf("%s %s: the day ends at %s, want %s", tc.zone, tc.at, got, tc.end)
		}
		if end.Format(time.DateOnly) == at.Format(time.DateOnly) || end.Add(-time.Second).Format(time.DateOnly) != at.Format(time.DateOnly) {
			t.Errorf("%s: %s is not the first moment of the next day", tc.zone, end)
		}
	}
}

func TestAutomationSpendNamesUnknownCosts(t *testing.T) {
	s := AutomationSpend{Unpriced: []UnpricedTurns{{Provider: "a", Model: "x", Turns: 1}, {Provider: "b", Turns: 2}, {Provider: "a", Model: "y", Turns: 3}}}
	if got := s.UnpricedTurns(); got != 6 {
		t.Errorf("%d turns, want 6", got)
	}
	if got := s.UnpricedProviders(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("providers %v, want a before b", got)
	}
}
