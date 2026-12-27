//go:build !js

package cronwake

import (
	"time"

	"github.com/robfig/cron/v3"
)

// soon is how near the next regular fire must be for a missed one to be left out: a schedule of every few minutes needs no making up.
const soon = time.Hour

// Missed returns the first fire of spec after from that nobody was there for, when it is worth making up for at now: once, however many were missed, and not when the next regular one comes soon.
func Missed(spec cron.Schedule, from, now time.Time) (time.Time, bool) {
	zone := Zone()
	at := spec.Next(from.In(zone))
	if at.IsZero() || at.After(now) {
		return time.Time{}, false
	}
	next := spec.Next(now.In(zone))
	return at, next.IsZero() || next.Sub(now) >= soon
}
