package city

import (
	"runtime/debug"
	"sync"
)

var loads struct {
	sync.Mutex
	running, percent int
}

// LoadLean makes Go collect the garbage of a loading scene early, until the returned function is called. Go otherwise lets the memory double before it collects, and a scene holds hundreds of megabytes while it is loaded. The campus uses it too, whose load can overlap that of the city: two counts would each restore what the other one had set.
func LoadLean() func() {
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
