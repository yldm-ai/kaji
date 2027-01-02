//go:build !js

package resources

import (
	"context"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// trafficCount is how many bytes went in and out of a device since it exists.
type trafficCount struct{ in, out uint64 }

// trafficMeter turns the counters of devices into bytes per second since its previous reading.
type trafficMeter struct {
	counts map[string]trafficCount
	at     time.Time
}

// read returns nil where nothing is counted, and when the previous reading is missing or so old that it says nothing about now. A device that is new or started over adds nothing to this reading.
func (m *trafficMeter) read(ctx context.Context, count func(context.Context) (map[string]trafficCount, error), now time.Time) *protocol.Traffic {
	counts, err := count(ctx)
	if err != nil || len(counts) == 0 {
		m.counts = nil
		return nil
	}
	prev, seconds := *m, now.Sub(m.at).Seconds()
	m.counts, m.at = counts, now
	if prev.counts == nil || seconds <= 0 || seconds > cpuMaxWindow.Seconds() {
		return nil
	}
	var t protocol.Traffic
	for name, c := range counts {
		if p, ok := prev.counts[name]; ok && c.in >= p.in && c.out >= p.out {
			t.In += float64(c.in-p.in) / seconds
			t.Out += float64(c.out-p.out) / seconds
		}
	}
	return &t
}

func diskCounts(ctx context.Context) (map[string]trafficCount, error) {
	disks, err := disk.IOCountersWithContext(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]trafficCount, len(disks))
	for name, c := range disks {
		if wholeDisk(name) {
			out[name] = trafficCount{c.ReadBytes, c.WriteBytes}
		}
	}
	return out, nil
}

// preferred keeps the network interfaces of the hardware, whose traffic the virtual ones on top count again. A container has only virtual ones, so there all but loopback stay.
func preferred(counts map[string]trafficCount, loopback, hardware func(string) bool) map[string]trafficCount {
	own := make(map[string]trafficCount, len(counts))
	for name, c := range counts {
		if hardware(name) {
			own[name] = c
		} else if loopback(name) {
			delete(counts, name)
		}
	}
	if len(own) > 0 {
		return own
	}
	return counts
}

// readSwap is how much memory the system moved to the disk, nil where it does not tell.
func readSwap(ctx context.Context) *uint64 {
	s, err := mem.SwapMemoryWithContext(ctx)
	if err != nil {
		return nil
	}
	return &s.Used
}
