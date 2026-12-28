//go:build !js

package eventhooks

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// mostUrgent returns the index of the event to handle first among n, or -1: the most severe one, among those what a session waits for, and then the oldest. Important events never expire, so those older than protocol.StaleEventAge come after the important ones that are not: behind a reader that falls back, everything new would otherwise arrive as late as the oldest is. at returns nil for an event to leave out. Events about the same protocol.HookEvent.Condition keep their order: the earlier one then goes with the urgency of the later one.
func mostUrgent(n int, now time.Time, at func(int) *protocol.HookEvent) int {
	best, first := -1, -1
	conditions := map[string]int{}
	for i := n - 1; i >= 0; i-- {
		ev := at(i)
		if ev == nil {
			continue
		}
		rank := 2 * protocol.SeverityRank(ev.Severity)
		if ev.Asks() {
			rank++
		}
		if ev.Important() && now.Sub(ev.Time) <= protocol.StaleEventAge {
			rank += 2 * len(protocol.Severities)
		}
		if c := ev.Condition(); c != "" {
			rank = max(rank, conditions[c])
			conditions[c] = rank
		}
		if rank >= best {
			best, first = rank, i
		}
	}
	return first
}
