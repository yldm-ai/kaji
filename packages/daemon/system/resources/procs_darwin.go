//go:build darwin && !ios

package resources

import (
	"context"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/yldm-ai/kaji/packages/daemon/internal/proctable"
)

const (
	procPIDTaskInfo = 4
)

// procTaskInfo matches Darwin's struct proc_taskinfo (identical layout on arm64 and amd64).
type procTaskInfo struct {
	VirtualSize      uint64
	ResidentSize     uint64
	TotalUser        uint64
	TotalSystem      uint64
	ThreadsUser      uint64
	ThreadsSystem    uint64
	Policy           int32
	Faults           int32
	Pageins          int32
	CowFaults        int32
	MessagesSent     int32
	MessagesReceived int32
	SyscallsMach     int32
	SyscallsUnix     int32
	Csw              int32
	Threadnum        int32
	Numrunning       int32
	Priority         int32
}

type machTimebaseInfo struct {
	Numer uint32
	Denom uint32
}

var (
	darwinProcOnce  sync.Once
	darwinProcReady bool
	symProcPidInfo  uintptr
	machTimeScale   float64
)

func initDarwinProc() {
	darwinProcOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		pidInfoSym, err := purego.Dlsym(lib, "proc_pidinfo")
		if err != nil || pidInfoSym == 0 {
			return
		}
		tbSym, err := purego.Dlsym(lib, "mach_timebase_info")
		if err != nil || tbSym == 0 {
			return
		}
		symProcPidInfo = pidInfoSym
		var tb machTimebaseInfo
		purego.SyscallN(tbSym, uintptr(unsafe.Pointer(&tb)))
		if tb.Denom == 0 {
			machTimeScale = 1.0
		} else {
			machTimeScale = float64(tb.Numer) / float64(tb.Denom)
		}
		darwinProcReady = true
	})
}

type darwinProcScratch struct {
	procs       []proctable.Entry
	ti          procTaskInfo
	pidArgs     [5]uintptr
	pidTable    pidMap
	firstChild  []int32
	nextSibling []int32
	visited     []uint64
	stack       []int32
}

var darwinProcPool = sync.Pool{
	New: func() any {
		return &darwinProcScratch{
			stack: make([]int32, 0, 32),
		}
	},
}

func fillDarwinTaskInfo(p *procInfo, sc *darwinProcScratch) {
	if !darwinProcReady {
		return
	}
	const tiSize = int32(unsafe.Sizeof(sc.ti))
	sc.pidArgs[0] = uintptr(int32(p.PID))
	sc.pidArgs[1] = procPIDTaskInfo
	sc.pidArgs[2] = 0
	sc.pidArgs[3] = uintptr(unsafe.Pointer(&sc.ti))
	sc.pidArgs[4] = uintptr(tiSize)
	r1, _, _ := purego.SyscallN(symProcPidInfo, sc.pidArgs[:]...)
	if int32(r1) != tiSize {
		return
	}
	p.RSS = sc.ti.ResidentSize
	p.CPUTime = time.Duration(float64(sc.ti.TotalUser+sc.ti.TotalSystem) * machTimeScale)
}

// elapsed is how long a process runs, 0 when that is not known.
func elapsed(e *proctable.Entry, nowUnixNano int64) time.Duration {
	if d := nowUnixNano - e.Started; e.Started > 0 && d > 0 {
		return time.Duration(d)
	}
	return 0
}

// listProcesses reads every process from the process table plus proc_pidinfo(PROC_PIDTASKINFO) for inspectable PIDs (skipping cross-UID PIDs that always fail EPERM for non-root).
func listProcesses(ctx context.Context) ([]procInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initDarwinProc()
	sc := darwinProcPool.Get().(*darwinProcScratch)
	defer darwinProcPool.Put(sc)

	entries, err := proctable.Entries(sc.procs[:0])
	if err != nil {
		return nil, err
	}
	sc.procs = entries
	nowUnixNano := time.Now().UnixNano()
	procs := make([]procInfo, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		pid := int(e.PID)
		if pid <= 0 {
			continue
		}
		info := procInfo{
			PID:     pid,
			PPID:    int(e.Parent),
			Elapsed: elapsed(e, nowUnixNano),
		}
		if e.Own {
			fillDarwinTaskInfo(&info, sc)
		}
		procs = append(procs, info)
	}
	return procs, nil
}

// listProcessesForOwners reads the process table, finds only the subtrees rooted at owners, and asks for the CPU time and memory of those processes alone. It reads nothing when there are no owners.
func listProcessesForOwners(ctx context.Context, owners []Owner) ([]procInfo, error) {
	if len(owners) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initDarwinProc()
	sc := darwinProcPool.Get().(*darwinProcScratch)
	defer darwinProcPool.Put(sc)

	entries, err := proctable.Entries(sc.procs[:0])
	if err != nil {
		return nil, err
	}
	sc.procs = entries
	now := time.Now()
	nowUnixNano := now.UnixNano()
	n := len(entries)
	sc.pidTable.reset(n)
	for i := range entries {
		pid := entries[i].PID
		if pid > 0 {
			sc.pidTable.set(pid, int32(i))
		}
	}
	// Quick check: if none of the requested owner PIDs exist, avoid building child links.
	anyPresent := false
	for _, o := range owners {
		if o.PID > 0 {
			if _, ok := sc.pidTable.get(int32(o.PID)); ok {
				anyPresent = true
				break
			}
		}
	}
	if !anyPresent {
		return nil, nil
	}

	if cap(sc.firstChild) < n {
		sc.firstChild = make([]int32, n)
		sc.nextSibling = make([]int32, n)
	} else {
		sc.firstChild = sc.firstChild[:n]
		sc.nextSibling = sc.nextSibling[:n]
		clear(sc.firstChild)
	}
	firstChild := sc.firstChild
	nextSibling := sc.nextSibling
	for i := range entries {
		pid := entries[i].PID
		ppid := entries[i].Parent
		if pid <= 0 || ppid <= 0 || ppid == pid {
			continue
		}
		if pIdx, ok := sc.pidTable.get(ppid); ok {
			nextSibling[i] = firstChild[pIdx]
			firstChild[pIdx] = int32(i + 1)
		}
	}

	words := (n + 63) / 64
	if cap(sc.visited) < words {
		sc.visited = make([]uint64, words)
	} else {
		sc.visited = sc.visited[:words]
		clear(sc.visited)
	}
	visited := sc.visited
	stack := sc.stack[:0]
	selected := make([]procInfo, 0, len(owners)*4)
	for _, o := range owners {
		if o.PID <= 0 {
			continue
		}
		rIdx, ok := sc.pidTable.get(int32(o.PID))
		if !ok || (visited[rIdx>>6]&(1<<(uint(rIdx)&63))) != 0 {
			continue
		}
		visited[rIdx>>6] |= 1 << (uint(rIdx) & 63)
		e := &entries[rIdx]
		rootElapsed := elapsed(e, nowUnixNano)
		rootInfo := procInfo{
			PID:     int(e.PID),
			PPID:    int(e.Parent),
			Elapsed: rootElapsed,
		}
		// If StartedAt mismatches, include the root so attribute() marks it gone without walking unrelated descendants.
		if !o.StartedAt.IsZero() {
			if !startedThen(now, rootElapsed, o.StartedAt) {
				selected = append(selected, rootInfo)
				continue
			}
		}
		fillDarwinTaskInfo(&rootInfo, sc)
		selected = append(selected, rootInfo)
		stack = append(stack[:0], rIdx)
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			pElapsed := elapsed(&entries[cur], nowUnixNano)
			for c1 := firstChild[cur]; c1 != 0; c1 = nextSibling[c1-1] {
				cIdx := c1 - 1
				if (visited[cIdx>>6] & (1 << (uint(cIdx) & 63))) != 0 {
					continue
				}
				child := &entries[cIdx]
				cElapsed := elapsed(child, nowUnixNano)
				if pElapsed > 0 && cElapsed > pElapsed+startSlack {
					continue
				}
				visited[cIdx>>6] |= 1 << (uint(cIdx) & 63)
				cInfo := procInfo{
					PID:     int(child.PID),
					PPID:    int(child.Parent),
					Elapsed: cElapsed,
				}
				fillDarwinTaskInfo(&cInfo, sc)
				selected = append(selected, cInfo)
				stack = append(stack, cIdx)
			}
		}
	}
	sc.stack = stack[:0]
	return selected, nil
}
