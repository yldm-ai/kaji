//go:build !js

package cronwake

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/thlib/go-timezone-local/tzlocal"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	zone     atomic.Pointer[time.Location]
	zoneMu   sync.Mutex
	zoneName string
	// readZone names the time zone the computer is set to.
	readZone = tzlocal.RuntimeTZ
)

// Zone is the time zone the computer is set to now. time.Local stays the one it had when the daemon started, while a laptop travels.
func Zone() *time.Location {
	if z := zone.Load(); z != nil {
		return z
	}
	return time.Local
}

// lookAtZone notices that the computer was set to another time zone.
func lookAtZone() {
	name, err := readZone()
	if err != nil {
		return
	}
	zoneMu.Lock()
	defer zoneMu.Unlock()
	if name == zoneName {
		return
	}
	first := zoneName == ""
	if !first {
		loc, err := time.LoadLocation(name)
		if err != nil {
			return
		}
		zone.Store(loc)
	}
	zoneName = name
}

// Parse reads a standard cron expression in the time zone tz, or in the one of this computer when tz is empty, which it follows when that changes.
//
// A fire at a fixed hour comes once a day also when the clocks change: one in the hour that summer time skips comes as much later as the clocks moved, and one in the hour that comes twice comes in the first of them. An expression for every hour fires in every hour there is. A monthly expression on one fixed day ("M H D * *") fires on the last day of months shorter than D.
func Parse(expr, tz string) (cron.Schedule, error) {
	var loc *time.Location
	if tz != "" {
		var err error
		if loc, err = time.LoadLocation(tz); err != nil {
			return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
		}
	}
	// robfig slices the zone name up to the first space, even when it is missing.
	if (strings.HasPrefix(expr, "TZ=") || strings.HasPrefix(expr, "CRON_TZ=")) && !strings.Contains(expr, " ") {
		return nil, fmt.Errorf("invalid cron expression %q: missing schedule after timezone", expr)
	}
	parsed, err := cron.ParseStandard(expr)
	if err != nil {
		return nil, fmt.Errorf("invalid cron expression %q: %w", expr, err)
	}
	spec, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return parsed, nil
	}
	if loc == nil && spec.Location != time.Local {
		loc = spec.Location
	}
	if spec.Hour&everyHour == everyHour {
		return hourlySpec{spec: *spec, loc: loc}, nil
	}
	wall := *spec
	wall.Location = time.UTC
	if monthly, ok := protocol.ParseMonthlyCron(expr, time.UTC); ok {
		return fixedSpec{wall: monthly, loc: loc}, nil
	}
	return fixedSpec{wall: &wall, loc: loc}, nil
}

// Match all 24 hour bits, whether written as * or as an explicit range.
const everyHour = (1 << 24) - 1

// clockChange is more than any change of the clocks.
const clockChange = 3 * time.Hour

// orHere is loc, or where the computer is now.
func orHere(loc *time.Location) *time.Location {
	if loc == nil {
		return Zone()
	}
	return loc
}

type hourlySpec struct {
	spec cron.SpecSchedule
	loc  *time.Location
}

func (s hourlySpec) Next(t time.Time) time.Time {
	loc := orHere(s.loc)
	s.spec.Location = loc
	return s.spec.Next(t.In(loc)).In(t.Location())
}

// fixedSpec fires at the times that wall gives, which knows no zone and so no change of the clocks: its UTC times are what a clock on the wall in loc shows.
type fixedSpec struct {
	wall cron.Schedule
	loc  *time.Location
}

func (s fixedSpec) Next(t time.Time) time.Time {
	loc := orHere(s.loc)
	from := t.In(loc)
	wall := onWall(from)
	if _, now := from.Zone(); now != offsetAt(from.Add(-clockChange)) {
		// A time that was skipped just now is behind the clock on the wall, and may still be to come.
		wall = wall.Add(-clockChange)
	}
	for {
		wall = s.wall.Next(wall)
		if wall.IsZero() {
			return wall
		}
		at := offWall(wall, loc)
		if !at.After(t) {
			continue
		}
		// A skipped time can move past a regular run. On Lord Howe, for
		// example, 02:15 moves to 02:45, but 02:30 still comes first.
		if onWall(at).After(wall) {
			start, _ := at.ZoneBounds()
			after := onWall(start).Add(-time.Second)
			if !from.Before(start) {
				after = onWall(from)
			}
			regular := s.wall.Next(after)
			if !regular.IsZero() && regular.Before(onWall(at)) {
				at = offWall(regular, loc)
			}
		}
		return at.In(t.Location())
	}
}

func onWall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

// offWall is when a clock on the wall in loc shows wall: the first of two such times, and for one that the clocks skip as much later as they moved.
func offWall(wall time.Time, loc *time.Location) time.Time {
	at := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
	before := time.Unix(wall.Unix()-int64(offsetAt(at.Add(-clockChange))), 0).In(loc)
	if onWall(before).Equal(wall) || !onWall(at).Equal(wall) {
		return before
	}
	return at
}

func offsetAt(t time.Time) int {
	_, offset := t.Zone()
	return offset
}
