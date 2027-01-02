//go:build !js

package schedule

import (
	"log"

	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxQueuedKajiEvents bounds the events of a Kaji that wait for one schedule's run. They can be many, because a run takes all that got too old at once, and a new question must not be refused behind them.
const maxQueuedKajiEvents = 1024

// isKajiEvent reports whether body is an event that the webhook of a Kaji sent as typ. A sample of `kaji control test` has no stream and is not one.
func isKajiEvent(typ string, body []byte) bool {
	if typ == "" || !gjson.ValidBytes(body) {
		return false
	}
	ev := gjson.ParseBytes(body)
	for _, field := range []string{"id", "serverId", "stream", "time"} {
		if ev.Get(field).String() == "" {
			return false
		}
	}
	return ev.Get("type").String() == typ
}

func queueLimit(ev protocol.ScheduleRunTrigger) int {
	if ev.KajiEvent != nil {
		return maxQueuedKajiEvents
	}
	return maxQueuedTriggers
}

// nextEventLocked returns the event that the next run is for, and which of the waiting ones it stands for. That is the oldest, as each event of another sender is work of its own. The events of a Kaji tell how things are, which is over once they are old: a run that has to wait for the one before it gets the most urgent of what is new, and one summary of what is not.
func (r *Runner) nextEventLocked(waiting []protocol.ScheduleRunTrigger) (protocol.ScheduleRunTrigger, []int) {
	if waiting[0].KajiEvent == nil || r.nextKajiEvent == nil {
		return waiting[0], []int{0}
	}
	var bodies [][]byte
	var at []int
	for i, ev := range waiting {
		if ev.KajiEvent != nil {
			bodies, at = append(bodies, ev.KajiEvent), append(at, i)
		}
	}
	body, taken, err := r.nextKajiEvent(bodies, r.now())
	if err != nil || len(taken) == 0 {
		log.Printf("choose among the %d events of a Kaji that wait: %v", len(bodies), err)
		return waiting[0], []int{0}
	}
	for i, j := range taken {
		taken[i] = at[j]
	}
	ev := waiting[taken[len(taken)-1]]
	if head := gjson.GetManyBytes(body, "type", "id"); head[0].String() != ev.Event {
		ev.Event, ev.DeliveryID = head[0].String(), head[1].String()
	}
	ev.KajiEvent = body
	return ev, taken
}
