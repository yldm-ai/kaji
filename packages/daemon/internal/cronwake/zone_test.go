//go:build !js

package cronwake

import (
	"errors"
	"testing"
	"time"
)

func TestParseZoneWithoutSchedule(t *testing.T) {
	for _, expr := range []string{"TZ=UTC", "CRON_TZ=Asia/Tokyo"} {
		if _, err := Parse(expr, ""); err == nil {
			t.Errorf("accepted %q without a schedule", expr)
		}
	}
}

// A time that the change to summer time skips is made up for on that day, and one that comes twice in autumn runs once.
func TestParseAcrossSummerTime(t *testing.T) {
	const ny, berlin = "America/New_York", "Europe/Berlin"
	for _, c := range []struct {
		name, expr, zone string
		day              string
		want             []string
	}{
		{"skipped", "30 2 * * *", ny, "2027-03-14", []string{"03:30 EDT"}},
		{"half hour jump", "15,30 2 * * *", "Australia/Lord_Howe", "2027-10-03", []string{"02:30 +11", "02:45 +11"}},
		{"skipped in Europe", "15 2 * * *", berlin, "2027-03-28", []string{"03:15 CEST"}},
		{"skipped on a day of the month", "30 2 14 * *", ny, "2027-03-14", []string{"03:30 EDT"}},
		{"skipped on a weekday", "30 2 * * 0", ny, "2027-03-14", []string{"03:30 EDT"}},
		{"skipped and due an hour later too", "30 1-3 * * *", ny, "2027-03-14", []string{"01:30 EST", "03:30 EDT"}},
		{"twice", "30 1 * * *", ny, "2027-11-07", []string{"01:30 EDT"}},
		{"twice in Europe", "15 2 * * *", berlin, "2027-10-31", []string{"02:15 CEST"}},
		{"after the change", "0 9 * * *", ny, "2027-03-14", []string{"09:00 EDT"}},
		{"no change", "30 2 * * *", ny, "2027-03-15", []string{"02:30 EDT"}},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		day, err := time.ParseInLocation(time.DateOnly, c.day, loc)
		if err != nil {
			t.Fatal(err)
		}
		spec, err := Parse(c.expr, c.zone)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for at := spec.Next(day.Add(-time.Second)); at.Before(day.AddDate(0, 0, 1)); at = spec.Next(at) {
			got = append(got, at.In(loc).Format("15:04 MST"))
			if len(got) > len(c.want) {
				break
			}
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: %q runs at %v, want %v", c.name, c.expr, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %q runs at %v, want %v", c.name, c.expr, got, c.want)
			}
		}
	}
}

// A schedule that is set again after the clocks moved, and before the time it makes up for, still makes up for it.
func TestParseKeepsASkippedTimeThatIsStillToCome(t *testing.T) {
	spec, err := Parse("45 2 * * *", "America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 3, 14, 7, 10, 0, 0, time.UTC) // 03:10 EDT
	if got := spec.Next(now); !got.Equal(now.Add(35 * time.Minute)) {
		t.Fatalf("next = %v", got)
	}
}

// What runs every hour runs in every hour there is.
func TestParseEveryHour(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, expr := range []string{"30 * * * *", "30 0-23 * * *"} {
		spec, err := Parse(expr, "America/New_York")
		if err != nil {
			t.Fatal(err)
		}
		for day, want := range map[time.Time]int{time.Date(2027, 3, 14, 0, 0, 0, 0, loc): 23, time.Date(2027, 11, 7, 0, 0, 0, 0, loc): 25} {
			n := 0
			for at := spec.Next(day.Add(-time.Second)); at.Before(day.AddDate(0, 0, 1)); at = spec.Next(at) {
				n++
			}
			if n != want {
				t.Errorf("%q runs %d times on %s, want %d", expr, n, day.Format(time.DateOnly), want)
			}
		}
	}
}

// A schedule without a zone of its own follows the computer to another one.
func TestParseFollowsTheComputer(t *testing.T) {
	name := "Asia/Tokyo"
	oldRead, oldName, oldZone := readZone, zoneName, zone.Load()
	t.Cleanup(func() { readZone, zoneName = oldRead, oldName; zone.Store(oldZone) })
	zoneName = ""
	zone.Store(nil)
	var fail error
	readZone = func() (string, error) { return name, fail }

	lookAtZone()
	if Zone() != time.Local {
		t.Fatal("the zone changed although the computer did not")
	}
	spec, err := Parse("0 9 * * *", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	name = "America/Los_Angeles"
	lookAtZone()
	if got, want := spec.Next(now), time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("nine o'clock in Los Angeles = %v, want %v", got.UTC(), want)
	}
	fail = errors.New("unread")
	lookAtZone()
	if Zone().String() != name {
		t.Fatalf("zone after a failed look = %v", Zone())
	}
}
