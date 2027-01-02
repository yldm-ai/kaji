package resources

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTrafficMeter(t *testing.T) {
	start := time.Now()
	var m trafficMeter
	read := func(after time.Duration, counts map[string]trafficCount) *protocol.Traffic {
		return m.read(t.Context(), func(context.Context) (map[string]trafficCount, error) { return counts, nil }, start.Add(after))
	}
	if got := read(0, map[string]trafficCount{"a": {100, 50}}); got != nil {
		t.Errorf("first reading %+v, want none", got)
	}
	if got := read(2*time.Second, map[string]trafficCount{"a": {300, 60}, "b": {9000, 9000}}); got == nil || *got != (protocol.Traffic{In: 100, Out: 5}) {
		t.Errorf("reading %+v, want 100 in and 5 out without the new device", got)
	}
	if got := read(3*time.Second, map[string]trafficCount{"a": {10, 5}, "b": {9500, 9100}}); got == nil || *got != (protocol.Traffic{In: 500, Out: 100}) {
		t.Errorf("reading %+v, want only the device that did not start over", got)
	}
	if got := read(3*time.Second+2*cpuMaxWindow, map[string]trafficCount{"a": {20, 5}}); got != nil {
		t.Errorf("reading %+v over minutes, want none", got)
	}
	if got := read(4*time.Second+2*cpuMaxWindow, nil); got != nil {
		t.Errorf("reading %+v without a device, want none", got)
	}
}

func TestPreferredInterfaces(t *testing.T) {
	loopback := func(name string) bool { return name == "lo" }
	got := preferred(map[string]trafficCount{"lo": {}, "eth0": {1, 1}, "docker0": {1, 1}}, loopback, func(name string) bool { return name == "eth0" })
	if len(got) != 1 || got["eth0"].in != 1 {
		t.Errorf("computer counts %v, want eth0 alone", got)
	}
	got = preferred(map[string]trafficCount{"lo": {}, "eth0": {1, 1}}, loopback, func(string) bool { return false })
	if len(got) != 1 || got["eth0"].in != 1 {
		t.Errorf("container counts %v, want all but loopback", got)
	}
}

func TestMachineStatusTellsTraffic(t *testing.T) {
	m := New(Sources{}, Options{})
	m.MachineStatus(t.Context())
	// The system may take a while to count the time that its processors were in use.
	var st protocol.MachineStatus
	for end := time.Now().Add(5 * time.Second); st.CPUBusyPercent == nil && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		m.machineAt = time.Time{}
		st = m.MachineStatus(t.Context())
	}
	if st.NetworkTraffic == nil || st.NetworkTraffic.In < 0 || st.NetworkTraffic.Out < 0 {
		t.Errorf("network traffic %+v", st.NetworkTraffic)
	}
	if st.CPUBusyPercent == nil || st.CPUSystemPercent == nil || *st.CPUSystemPercent > *st.CPUBusyPercent {
		t.Errorf("the system uses %v of %v busy", st.CPUSystemPercent, st.CPUBusyPercent)
	}
}
