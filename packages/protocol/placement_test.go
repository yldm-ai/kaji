package protocol

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestParseHostLabels(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want map[string]string
		bad  bool
	}{
		{in: ""},
		{in: " , "},
		{in: "gpu=yes, zone = home,", want: map[string]string{"gpu": "yes", "zone": "home"}},
		{in: "xcode=", want: map[string]string{"xcode": ""}},
		{in: "gpu=yes,gpu=yes", want: map[string]string{"gpu": "yes"}},
		{in: "gpu=yes,gpu=no", bad: true},
		{in: "gpu", bad: true},
		{in: "=yes", bad: true},
		{in: "a=b=c", bad: true},
		{in: "a b=c", bad: true},
	} {
		got, err := ParseHostLabels(tc.in)
		if tc.bad {
			if err == nil {
				t.Errorf("%q gave %v", tc.in, got)
			}
			continue
		}
		if err != nil || !maps.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%q gave %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	if got := FormatHostLabels(map[string]string{"zone": "home", "gpu": "yes", "xcode": ""}); got != "gpu=yes,xcode=,zone=home" {
		t.Errorf("formatted %q", got)
	}
}

func TestParseHostTaints(t *testing.T) {
	if got, err := ParseHostTaints("ci, team=web,ci,"); err != nil || !slices.Equal(got, []string{"ci", "team=web"}) {
		t.Errorf("%v, %v", got, err)
	}
	if got, err := ParseHostTaints(" "); err != nil || got != nil {
		t.Errorf("an empty list gave %v, %v", got, err)
	}
	for _, bad := range []string{"=x", "a=b=c", "two words", "*"} {
		if got, err := ParseHostTaints(bad); err == nil {
			t.Errorf("%q gave %v", bad, got)
		}
	}
}

// A daemon tells a client that clears the labels from one that does not know them by whether they are sent.
func TestEmptyLabelsAndTaintsAreSent(t *testing.T) {
	raw, err := json.Marshal(PlacementConfig{})
	if err != nil || !strings.Contains(string(raw), `"labels":null`) || !strings.Contains(string(raw), `"taints":null`) {
		t.Errorf("%s, %v", raw, err)
	}
}

func TestPlacementCapacityCountsWhatFitsNow(t *testing.T) {
	load := func(running, slots int) *HostLoad {
		return &HostLoad{Running: running, Reserved: 1, Slots: &slots, Caps: PlacementConfig{MaxSessions: 8}}
	}
	running, slots, limit := PlacementCapacity([]PlacementHost{{Load: load(2, 3)}, {Load: load(0, 5), Reason: PlacementOffline}, {}})
	if running != 4 || slots != 3 || limit != 16 {
		t.Fatalf("capacity = %d running, %d slots, %d at most", running, slots, limit)
	}
	// Idle hosts would not get their full disks back: the first could still take one more session, the second none.
	full := func(gb uint64) PlacementHost {
		l := load(1, 0)
		l.DiskFree, l.Caps.MinFreeDiskGB, l.Caps.SessionDiskGB = new(gb<<30), 10, 2
		return PlacementHost{Load: l, Reason: PlacementDisk}
	}
	if _, _, limit := PlacementCapacity([]PlacementHost{full(13), full(2)}); limit != 3+2 {
		t.Fatalf("%d at most with full disks", limit)
	}
}

func TestPlacementReasonTextHasTheNumbers(t *testing.T) {
	cpu, free := 85.0, uint64(3)<<30
	load := &HostLoad{CPUPercent: &cpu, DiskFree: &free, Caps: PlacementConfig{MaxSessions: 8, MaxCPUPercent: 80, MinFreeDiskGB: 5}}
	for reason, want := range map[string]string{
		PlacementCPU: "80", PlacementDisk: "3 GB of disk space is free, and 5 GB", PlacementSessions: "8 sessions", PlacementNoAgents: "sign in", PlacementNoAnswer: "did not answer", PlacementNoSlot: "CPU 85% of 80%",
	} {
		if got := PlacementReasonText(reason, load, HostRules{}); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q in it", reason, got, want)
		}
		if got := PlacementReasonText(reason, nil, HostRules{}); got == "" {
			t.Errorf("%s has no words without a load", reason)
		}
	}
}

func TestPlacementNoSlotIgnoresStaleLoadAverageWithMeasuredCPU(t *testing.T) {
	cpu, mem, load1 := 20.0, 84.0, 47.0
	measured := &HostLoad{
		Cores:         20,
		CPUPercent:    &cpu,
		MemoryPercent: &mem,
		Load1:         &load1,
		Score:         mem / 85.0,
		Caps:          PlacementConfig{MaxCPUPercent: 80, MaxMemoryPercent: 85},
	}
	got := PlacementReasonText(PlacementNoSlot, measured, HostRules{})
	if strings.Contains(got, "load average") {
		t.Fatalf("measured CPU blamed stale load average: %q", got)
	}
	if !strings.Contains(got, "memory 84% of 85%") {
		t.Fatalf("missing actual memory shortage: %q", got)
	}

	fallback := *measured
	fallback.CPUFromLoad = true
	if got := PlacementReasonText(PlacementNoSlot, &fallback, HostRules{}); got != "has no free slot: its load average is 47 on 20 cores" {
		t.Fatalf("fallback load average reason = %q", got)
	}

	legacy := *measured
	legacy.Score = 2.35
	if got := PlacementReasonText(PlacementNoSlot, &legacy, HostRules{}); got != "has no free slot: its load average is 47 on 20 cores" {
		t.Fatalf("legacy load-scored reason = %q", got)
	}
}

func TestReasonNamesTheCapThatIsClose(t *testing.T) {
	cpu, memory := 36.0, 79.0
	l := HostLoad{CPUPercent: &cpu, MemoryPercent: &memory, NearCap: PlacementMemory, Caps: PlacementConfig{MaxCPUPercent: 80, MaxMemoryPercent: 87}}
	if got, want := PlacementReasonText(PlacementNoSlot, &l, HostRules{}), "has no free slot: its memory is too close to its cap for new work (CPU 36% of 80%, memory 79% of 87%)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
