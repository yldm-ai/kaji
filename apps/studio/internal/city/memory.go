package city

import (
	"runtime/debug"
	"sync"
)

var loads struct {
	sync.Mutex
	running, percent int
}

// loadLean makes Go collect the garbage of a loading scene early, until the returned function is called.
// Go otherwise lets memory double before collecting, and a 3D scene allocates tens to hundreds of megabytes while loading.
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
