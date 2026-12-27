//go:build !js

package placement

import (
	"math"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	spanCount  = 128
	daySeconds = int64(24 * time.Hour / time.Second)
	// Three missed history samples break a run. Do not charge sleeping time
	// to whichever condition preceded it.
	spanGap = int64(3 * historyStep / time.Second)
)

type placementHistory []protocol.PlacementSpan

func (h *placementHistory) observe(at int64, reason string, load *protocol.HostLoad) {
	spans := *h
	if n := len(spans); n > 0 {
		prev := &spans[n-1]
		switch {
		case at < prev.End:
			spans = nil // a clock reversal invalidates the timeline
		case at-prev.End <= spanGap:
			prev.End = at
			if reason == prev.Reason {
				return
			}
		}
	}
	// Bound the cost even when a host repeatedly crosses a limit.
	if len(spans) == spanCount {
		spans = spans[:copy(spans, spans[1:])]
	}
	s := protocol.PlacementSpan{Start: at, End: at, Reason: reason}
	switch reason {
	case protocol.PlacementCPU:
		s.Value, s.Limit = rounded(load.CPUPercent), load.Caps.MaxCPUPercent
	case protocol.PlacementMemory:
		s.Value, s.Limit = rounded(load.MemoryPercent), load.Caps.MaxMemoryPercent
	case protocol.PlacementSessions:
		n := float64(load.Running + load.Reserved)
		s.Value, s.Limit = &n, load.Caps.MaxSessions
	case protocol.PlacementDisk:
		if load.DiskFree != nil {
			gb := math.Floor(float64(*load.DiskFree)*10/(1<<30)) / 10
			s.Value = &gb
		}
		s.Limit = load.Caps.MinFreeDiskGB
	}
	*h = append(spans, s)
}

func rounded(value *float64) *float64 {
	if value == nil {
		return nil
	}
	v := tenth(value)
	return &v
}

// PlacementHistory returns a copy independent of both the live readings and
// other callers. Like History, it is only copied for a fleet status request.
func (p *Placer) PlacementHistory(id string) []protocol.PlacementSpan {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.readings[id]
	if r == nil {
		return nil
	}
	spans := r.spans
	cutoff := p.now().Unix() - daySeconds
	for len(spans) > 0 && spans[0].End <= cutoff {
		spans = spans[1:]
	}
	out := append([]protocol.PlacementSpan(nil), spans...)
	for i, s := range out {
		if s.Value != nil {
			v := *s.Value
			out[i].Value = &v
		}
	}
	return out
}
