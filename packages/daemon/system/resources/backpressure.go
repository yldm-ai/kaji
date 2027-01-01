//go:build !js

package resources

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/proctable"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HostState is a point-in-time reading of host load, memory and optional disk free space used for build and rollout backpressure.
type HostState struct {
	Cores int
	Load1 *float64
	// CPUBusyPercent is how much of the processors was in use, and nil where the load says enough.
	CPUBusyPercent  *float64
	MemoryTotal     *uint64
	MemoryAvailable *uint64
	DiskFree        *uint64
}

// roomyPercent is how much of the processors can be in use on a host whose load does not count.
const roomyPercent = 75

// loadPerCore is the load that work has to share the processors with. On a Mac threads of the background class, as those of booted simulators and of Spotlight, run on the efficiency cores alone. They raise the load by more than a hundred while they wait for these, and take nothing from a build. With a quarter of the processors idle, the share in use stands for the load.
func (st HostState) loadPerCore() (float64, bool) {
	if st.Load1 == nil || st.Cores <= 0 {
		return 0, false
	}
	perCore := *st.Load1 / float64(st.Cores)
	if st.CPUBusyPercent != nil && *st.CPUBusyPercent <= roomyPercent {
		perCore = min(perCore, *st.CPUBusyPercent/100)
	}
	return perCore, true
}

// PressureAssessment describes the highest active pressure on a host along with a plain-language reason.
type PressureAssessment struct {
	Severity string
	Kind     string
	Reason   string
}

// Severe reports whether the host is under severe pressure.
func (a PressureAssessment) Severe() bool { return a.Severity == protocol.PressureSevere }

// Warning reports whether the host is under warning-level pressure.
func (a PressureAssessment) Warning() bool { return a.Severity == protocol.PressureWarning }

// Active reports whether warning or severe pressure is active.
func (a PressureAssessment) Active() bool { return a.Severity != "" }

// ReadHostState reads the current host load, memory and (when diskDir is non-empty) disk free space without spawning external commands. On a Mac with a high load it takes pressureSampleWindow.
func ReadHostState(ctx context.Context, diskDir string) HostState {
	st := HostState{Cores: max(1, runtime.NumCPU())}
	if v, ok := readLoad1(ctx); ok {
		st.Load1 = &v
		// Only a Mac has the background class, and a load that holds nothing back needs no second look.
		if runtime.GOOS == "darwin" && v/float64(st.Cores) >= DefaultThresholds().LoadExit {
			if busy, ok := sampleCPU(ctx, hostProvider{}, pressureSampleWindow); ok {
				st.CPUBusyPercent = &busy
			}
		}
	}
	if total, avail, ok := readMemory(ctx); ok {
		st.MemoryTotal, st.MemoryAvailable = &total, &avail
	}
	if diskDir != "" {
		if free, _, err := DiskUsage(diskDir); err == nil {
			st.DiskFree = &free
		}
	}
	return st
}

// pressureSampleWindow is how long the use of the processors is measured. It jumps within a second while many short programs run.
const pressureSampleWindow = 2 * time.Second

// sampleCPU measures for window how much of the processors is in use.
func sampleCPU(ctx context.Context, sys provider, window time.Duration) (busy float64, ok bool) {
	before, err := sys.cpuTimes(ctx)
	if err != nil {
		return 0, false
	}
	select {
	case <-ctx.Done():
		return 0, false
	case <-time.After(window):
	}
	after, err := sys.cpuTimes(ctx)
	if err != nil {
		return 0, false
	}
	now := time.Now()
	return newCPUReading(after, now).busyPercentSince(newCPUReading(before, now.Add(-window)))
}

// AssessPressure evaluates st against th (or DefaultThresholds when th is zero) and returns the highest-severity pressure with a plain reason.
func AssessPressure(st HostState, th Thresholds) PressureAssessment {
	if th == (Thresholds{}) {
		th = DefaultThresholds()
	}
	var best PressureAssessment
	consider := func(a PressureAssessment) {
		if !a.Active() {
			return
		}
		if !best.Active() || (a.Severe() && !best.Severe()) {
			best = a
		}
	}

	if st.DiskFree != nil {
		free := *st.DiskFree
		switch {
		case th.DiskSevere > 0 && free < th.DiskSevere:
			consider(PressureAssessment{
				Severity: protocol.PressureSevere,
				Kind:     protocol.PressureDisk,
				Reason:   fmt.Sprintf("disk free space is severe (%.1f GB free)", float64(free)/1e9),
			})
		case th.DiskEnter > 0 && free < th.DiskEnter:
			consider(PressureAssessment{
				Severity: protocol.PressureWarning,
				Kind:     protocol.PressureDisk,
				Reason:   fmt.Sprintf("disk free space is low (%.1f GB free)", float64(free)/1e9),
			})
		}
	}

	if st.MemoryTotal != nil && st.MemoryAvailable != nil && *st.MemoryTotal > 0 {
		total, avail := *st.MemoryTotal, *st.MemoryAvailable
		frac := float64(avail) / float64(total)
		switch {
		case th.MemorySevere > 0 && frac < th.MemorySevere:
			consider(PressureAssessment{
				Severity: protocol.PressureSevere,
				Kind:     protocol.PressureMemory,
				Reason:   fmt.Sprintf("host memory pressure is severe (%.1f GB available of %.1f GB)", float64(avail)/1e9, float64(total)/1e9),
			})
		case th.MemoryEnter > 0 && frac < th.MemoryEnter:
			consider(PressureAssessment{
				Severity: protocol.PressureWarning,
				Kind:     protocol.PressureMemory,
				Reason:   fmt.Sprintf("host memory pressure is high (%.1f GB available of %.1f GB)", float64(avail)/1e9, float64(total)/1e9),
			})
		}
	}

	if perCore, ok := st.loadPerCore(); ok {
		load1 := *st.Load1
		switch {
		case th.LoadSevere > 0 && perCore >= th.LoadSevere:
			consider(PressureAssessment{
				Severity: protocol.PressureSevere,
				Kind:     protocol.PressureCPU,
				Reason:   fmt.Sprintf("host CPU pressure is severe (load %.1f on %d cores)", load1, st.Cores),
			})
		case th.LoadEnter > 0 && perCore >= th.LoadEnter:
			consider(PressureAssessment{
				Severity: protocol.PressureWarning,
				Kind:     protocol.PressureCPU,
				Reason:   fmt.Sprintf("host CPU pressure is high (load %.1f on %d cores)", load1, st.Cores),
			})
		}
	}

	return best
}

// BuildParallelism caps requested build/test parallelism maxProcs based on current host load and available memory. It always returns at least 1.
func BuildParallelism(maxProcs int, st HostState, th Thresholds) int {
	if maxProcs <= 1 {
		return 1
	}
	if th == (Thresholds{}) {
		th = DefaultThresholds()
	}
	limit := maxProcs

	if perCore, ok := st.loadPerCore(); ok {
		loadSevere := th.LoadSevere
		if loadSevere <= 0 {
			loadSevere = DefaultThresholds().LoadSevere
		}
		loadEnter := th.LoadEnter
		if loadEnter <= 0 {
			loadEnter = DefaultThresholds().LoadEnter
		}
		loadExit := th.LoadExit
		if loadExit <= 0 {
			loadExit = DefaultThresholds().LoadExit
		}
		switch {
		case perCore >= loadSevere || perCore >= (loadEnter+loadSevere)/2:
			limit = 1
		case perCore >= loadEnter:
			limit = min(limit, max(1, maxProcs/4))
		case perCore >= loadExit:
			limit = min(limit, max(1, maxProcs/2))
		case perCore >= loadExit*0.75:
			limit = min(limit, max(1, (maxProcs*3)/4))
		}
	}

	if st.MemoryTotal != nil && st.MemoryAvailable != nil && *st.MemoryTotal > 0 {
		frac := float64(*st.MemoryAvailable) / float64(*st.MemoryTotal)
		memEnter := th.MemoryEnter
		if memEnter <= 0 {
			memEnter = DefaultThresholds().MemoryEnter
		}
		memExit := th.MemoryExit
		if memExit <= 0 {
			memExit = DefaultThresholds().MemoryExit
		}
		switch {
		case frac < memEnter:
			limit = 1
		case frac < memExit:
			limit = min(limit, max(1, maxProcs/4))
		case frac < 0.25:
			limit = min(limit, max(1, maxProcs/2))
		}
	}

	return max(1, limit)
}

type simProcess struct {
	pid  int32
	name string
	args []string
}

// simctlBusySubcommands are simctl operations that boot, install, launch or drive simulator workloads, as opposed to read-only queries like `simctl list`.
var simctlBusySubcommands = []string{"boot", "install", "launch", "spawn", "io", "ui", "push", "clone", "create", "erase"}

// RunningSimulatorTest reports whether an iOS/Xcode simulator build or test workload (such as xcodebuild, xctest, a *TestHost app, or a mutating simctl command) is currently running on this host, along with a plain-language description.
func RunningSimulatorTest(ctx context.Context) (string, bool) {
	procs, err := proctable.All(ctx)
	if err != nil {
		return "", false
	}
	self := int32(os.Getpid())
	var live []simProcess
	for _, p := range procs {
		if ctx.Err() != nil {
			return "", false
		}
		if p.Pid == self {
			continue
		}
		name, err := proctable.Name(ctx, p)
		if err != nil || name == "" {
			continue
		}
		args, _ := p.CmdlineSliceWithContext(ctx)
		if len(args) == 0 && proctable.Ended(ctx, p) {
			continue
		}
		live = append(live, simProcess{pid: p.Pid, name: name, args: args})
	}
	return detectSimulatorTest(live)
}

func detectSimulatorTest(procs []simProcess) (string, bool) {
	for _, p := range procs {
		name := p.name
		lower := strings.ToLower(strings.TrimSuffix(name, ".exe"))
		switch {
		case lower == "xcodebuild":
			return "Xcode build/test (xcodebuild) is running", true
		case lower == "xctest":
			return "Xcode test runner (xctest) is running", true
		case isSimulatorTestHostName(lower):
			return fmt.Sprintf("iOS simulator test (%s) is running", name), true
		case lower == "simctl":
			if sub, ok := simctlBusySubcommand(p.args, false); ok {
				return fmt.Sprintf("simulator workload (simctl %s) is running", sub), true
			}
		case lower == "xcrun":
			if sub, ok := simctlBusySubcommand(p.args, true); ok {
				return fmt.Sprintf("simulator workload (simctl %s) is running", sub), true
			}
		}
		// On macOS some process names are truncated at 15 chars; inspect argv[0] basename too.
		if len(p.args) > 0 {
			base := filepath.Base(p.args[0])
			baseLower := strings.ToLower(strings.TrimSuffix(base, ".exe"))
			if isSimulatorTestHostName(baseLower) {
				return fmt.Sprintf("iOS simulator test (%s) is running", base), true
			}
		}
	}
	return "", false
}

func isSimulatorTestHostName(lower string) bool {
	return strings.Contains(lower, "testhost") ||
		strings.HasSuffix(lower, "tests-runner") ||
		strings.HasSuffix(lower, "uitests-runner")
}

func simctlBusySubcommand(args []string, viaXcrun bool) (string, bool) {
	if len(args) < 2 {
		return "", false
	}
	start := 1
	if viaXcrun {
		idx := slices.IndexFunc(args[1:], func(a string) bool { return a == "simctl" })
		if idx < 0 {
			return "", false
		}
		start = idx + 2
	}
	for _, arg := range args[start:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if slices.Contains(simctlBusySubcommands, strings.ToLower(arg)) {
			return arg, true
		}
		return "", false
	}
	return "", false
}
