//go:build !js

package resources

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAssessPressure(t *testing.T) {
	th := DefaultThresholds()
	gib100 := uint64(100) << 30
	gib20 := uint64(20) << 30
	gib8 := uint64(8) << 30
	gib3 := uint64(3) << 30
	gib20Free := uint64(20) << 30
	gib4Free := uint64(4) << 30
	gibHalfFree := uint64(512) << 20

	loadOK := 4.0
	loadWarn := 18.0
	loadSevere := 45.0

	cases := []struct {
		name         string
		st           HostState
		wantSeverity string
		wantKind     string
		wantSubstr   string
	}{
		{
			name: "healthy",
			st:   HostState{Cores: 10, Load1: &loadOK, MemoryTotal: &gib100, MemoryAvailable: &gib20, DiskFree: &gib20Free},
		},
		{
			name:         "cpu warning",
			st:           HostState{Cores: 10, Load1: &loadWarn, MemoryTotal: &gib100, MemoryAvailable: &gib20},
			wantSeverity: protocol.PressureWarning,
			wantKind:     protocol.PressureCPU,
			wantSubstr:   "load 18.0 on 10 cores",
		},
		{
			name:         "cpu severe",
			st:           HostState{Cores: 10, Load1: &loadSevere, MemoryTotal: &gib100, MemoryAvailable: &gib20},
			wantSeverity: protocol.PressureSevere,
			wantKind:     protocol.PressureCPU,
			wantSubstr:   "CPU pressure is severe",
		},
		{
			name:         "memory warning",
			st:           HostState{Cores: 10, Load1: &loadOK, MemoryTotal: &gib100, MemoryAvailable: &gib8},
			wantSeverity: protocol.PressureWarning,
			wantKind:     protocol.PressureMemory,
			wantSubstr:   "memory pressure is high",
		},
		{
			name:         "memory severe beats cpu warning",
			st:           HostState{Cores: 10, Load1: &loadWarn, MemoryTotal: &gib100, MemoryAvailable: &gib3},
			wantSeverity: protocol.PressureSevere,
			wantKind:     protocol.PressureMemory,
			wantSubstr:   "memory pressure is severe",
		},
		{
			name:         "disk warning",
			st:           HostState{Cores: 10, Load1: &loadOK, DiskFree: &gib4Free},
			wantSeverity: protocol.PressureWarning,
			wantKind:     protocol.PressureDisk,
			wantSubstr:   "disk free space is low",
		},
		{
			name:         "disk severe beats cpu severe",
			st:           HostState{Cores: 10, Load1: &loadSevere, DiskFree: &gibHalfFree},
			wantSeverity: protocol.PressureSevere,
			wantKind:     protocol.PressureDisk,
			wantSubstr:   "disk free space is severe",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessPressure(tc.st, th)
			if got.Severity != tc.wantSeverity || got.Kind != tc.wantKind {
				t.Fatalf("got %+v, want severity=%q kind=%q", got, tc.wantSeverity, tc.wantKind)
			}
			if tc.wantSubstr != "" && !strings.Contains(got.Reason, tc.wantSubstr) {
				t.Fatalf("reason %q does not contain %q", got.Reason, tc.wantSubstr)
			}
		})
	}
}

func TestBuildParallelism(t *testing.T) {
	th := DefaultThresholds()
	gib100 := uint64(100) << 30
	gib50 := uint64(50) << 30
	gib20 := uint64(20) << 30
	gib12 := uint64(12) << 30
	gib8 := uint64(8) << 30

	load := func(v float64) *float64 { return &v }

	cases := []struct {
		name     string
		maxProcs int
		st       HostState
		want     int
	}{
		{"idle", 10, HostState{Cores: 10, Load1: load(3.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 10},
		{"moderate load", 10, HostState{Cores: 10, Load1: load(8.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 7},
		{"elevated load", 10, HostState{Cores: 10, Load1: load(11.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 5},
		{"warning load", 10, HostState{Cores: 10, Load1: load(16.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 2},
		{"near-severe load", 10, HostState{Cores: 10, Load1: load(23.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 1},
		{"severe load", 10, HostState{Cores: 10, Load1: load(480.0), MemoryTotal: &gib100, MemoryAvailable: &gib50}, 1},
		{"low memory caps parallelism", 10, HostState{Cores: 10, Load1: load(2.0), MemoryTotal: &gib100, MemoryAvailable: &gib20}, 5},
		{"tight memory", 10, HostState{Cores: 10, Load1: load(2.0), MemoryTotal: &gib100, MemoryAvailable: &gib12}, 2},
		{"critical memory", 10, HostState{Cores: 10, Load1: load(2.0), MemoryTotal: &gib100, MemoryAvailable: &gib8}, 1},
		{"minimum is 1", 1, HostState{Cores: 10, Load1: load(50.0)}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BuildParallelism(tc.maxProcs, tc.st, th); got != tc.want {
				t.Fatalf("BuildParallelism(%d) = %d, want %d", tc.maxProcs, got, tc.want)
			}
		})
	}
}

// The load of a Mac with booted simulators was 120 to 230 on 10 cores while a third of them was idle, and every build waited for ten minutes.
func TestALoadOfBackgroundWorkHoldsNothingBack(t *testing.T) {
	load := 190.0
	for _, c := range []struct {
		busy     float64
		severity string
		procs    int
	}{{60, "", 10}, {75, "", 7}, {90, protocol.PressureSevere, 1}} {
		st := HostState{Cores: 10, Load1: &load, CPUBusyPercent: &c.busy}
		if got := AssessPressure(st, Thresholds{}); got.Severity != c.severity {
			t.Errorf("%v%% in use: %+v, want %q", c.busy, got, c.severity)
		}
		if got := BuildParallelism(10, st, Thresholds{}); got != c.procs {
			t.Errorf("%v%% in use: %d processors, want %d", c.busy, got, c.procs)
		}
	}
	little := uint64(1) << 30
	total := little * 100
	busy := 40.0
	if got := AssessPressure(HostState{Cores: 10, Load1: &load, CPUBusyPercent: &busy, MemoryTotal: &total, MemoryAvailable: &little}, Thresholds{}); got.Kind != protocol.PressureMemory || !got.Severe() {
		t.Errorf("idle processors hide that the memory is short: %+v", got)
	}
}

type cpuTicks struct {
	provider
	readings []cpu.TimesStat
}

func (c *cpuTicks) cpuTimes(context.Context) (cpu.TimesStat, error) {
	if len(c.readings) == 0 {
		return cpu.TimesStat{}, errNoCPUTimes
	}
	t := c.readings[0]
	c.readings = c.readings[1:]
	return t, nil
}

func TestTheUseOfTheProcessorsIsMeasured(t *testing.T) {
	from := cpu.TimesStat{User: 1000, System: 500, Idle: 9000}
	if busy, ok := sampleCPU(t.Context(), &cpuTicks{readings: []cpu.TimesStat{from, {User: 1005, System: 507, Idle: 9008}}}, time.Millisecond); !ok || busy != 60 {
		t.Errorf("%v%% in use, %v, want 60", busy, ok)
	}
	if _, ok := sampleCPU(t.Context(), &cpuTicks{readings: []cpu.TimesStat{from}}, time.Millisecond); ok {
		t.Error("one reading says how much is in use")
	}
}

func TestDetectSimulatorTest(t *testing.T) {
	cases := []struct {
		name       string
		procs      []simProcess
		wantMatch  bool
		wantSubstr string
	}{
		{
			name:  "normal host",
			procs: []simProcess{{pid: 10, name: "kaji-cli"}, {pid: 11, name: "git"}},
		},
		{
			name:  "read-only simctl list does not trigger",
			procs: []simProcess{{pid: 12, name: "xcrun", args: []string{"xcrun", "simctl", "list", "--json", "devices"}}},
		},
		{
			name:  "direct simctl list does not trigger",
			procs: []simProcess{{pid: 13, name: "simctl", args: []string{"simctl", "list"}}},
		},
		{
			name:       "xcodebuild triggers",
			procs:      []simProcess{{pid: 20, name: "xcodebuild", args: []string{"xcodebuild", "test"}}},
			wantMatch:  true,
			wantSubstr: "xcodebuild",
		},
		{
			name:       "xctest triggers",
			procs:      []simProcess{{pid: 21, name: "xctest"}},
			wantMatch:  true,
			wantSubstr: "xctest",
		},
		{
			name:       "YldmKeyboardTestHost triggers",
			procs:      []simProcess{{pid: 22, name: "YldmKeyboardTestHost"}},
			wantMatch:  true,
			wantSubstr: "YldmKeyboardTestHost",
		},
		{
			name:       "truncated macOS process name matched via argv0",
			procs:      []simProcess{{pid: 23, name: "YldmKeyboardTes", args: []string{"/DerivedData/YldmKeyboardTestHost.app/YldmKeyboardTestHost"}}},
			wantMatch:  true,
			wantSubstr: "YldmKeyboardTestHost",
		},
		{
			name:       "UITests-Runner triggers",
			procs:      []simProcess{{pid: 24, name: "KajiUITests-Runner"}},
			wantMatch:  true,
			wantSubstr: "KajiUITests-Runner",
		},
		{
			name:       "simctl spawn triggers",
			procs:      []simProcess{{pid: 25, name: "xcrun", args: []string{"xcrun", "simctl", "spawn", "booted", "foo"}}},
			wantMatch:  true,
			wantSubstr: "simctl spawn",
		},
		{
			name:       "simctl boot triggers",
			procs:      []simProcess{{pid: 26, name: "simctl", args: []string{"simctl", "boot", "UDID"}}},
			wantMatch:  true,
			wantSubstr: "simctl boot",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := detectSimulatorTest(tc.procs)
			if ok != tc.wantMatch {
				t.Fatalf("got (%q, %v), want match=%v", reason, ok, tc.wantMatch)
			}
			if tc.wantSubstr != "" && !strings.Contains(reason, tc.wantSubstr) {
				t.Fatalf("reason %q does not contain %q", reason, tc.wantSubstr)
			}
		})
	}
}
