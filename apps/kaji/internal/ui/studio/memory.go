package studio

import (
	"runtime"
	"runtime/debug"
	"sync"
)

var loads struct {
	sync.Mutex
	running, percent int
}

// loadLean makes Go collect the garbage of a loading scene early, until the returned function is called. Go otherwise lets the memory double before it collects, and a scene holds hundreds of megabytes while it is loaded.
func loadLean() func() {
	loads.Lock()
	defer loads.Unlock()
	if loads.running++; loads.running == 1 {
		loads.percent = debug.SetGCPercent(30)
	}
	return func() {
		loads.Lock()
		defer loads.Unlock()
		if loads.running--; loads.running == 0 {
			debug.SetGCPercent(loads.percent)
		}
	}
}

// giveMemoryBack returns the memory that loading a scene left free to the system.
//
// macOS does not take back a page that was in use while the process started another one, as Go does that with a fork: it stays with the app until it has been written again. Kaji starts processes at any time, so on macOS this writes the free pages once and then frees them.
func giveMemoryBack() {
	debug.FreeOSMemory()
	if runtime.GOOS != "darwin" {
		return
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	const block = 4 << 20
	free := make([][]byte, 0, (m.HeapSys-m.HeapInuse)/block)
	for range cap(free) {
		b := make([]byte, block)
		for i := 0; i < len(b); i += 4 << 10 {
			b[i] = 1
		}
		free = append(free, b)
	}
	runtime.KeepAlive(free)
	free = nil
	debug.FreeOSMemory()
}
