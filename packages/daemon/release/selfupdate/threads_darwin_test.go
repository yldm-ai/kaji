//go:build darwin && !ios

package selfupdate

import (
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

// A thread of low priority does not end while the computer is busy, and the program is replaced only after it ended.
func TestNoThreadOfLowPriorityHoldsUpTheReplacement(t *testing.T) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	var queue func(class int, flags uint) uintptr
	var async func(queue, arg, fn uintptr)
	purego.RegisterLibFunc(&queue, lib, "dispatch_get_global_queue")
	purego.RegisterLibFunc(&async, lib, "dispatch_async_f")
	sleep, err := purego.Dlsym(lib, "sleep")
	if err != nil {
		t.Fatal(err)
	}
	const background = 0x09 // QOS_CLASS_BACKGROUND
	async(queue(background, 0), 30, sleep)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		low, err := lowThreads()
		if err != nil {
			t.Fatal(err)
		}
		if len(low) > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the system started no thread for background work")
		}
	}
	_ = replaceProgram(func(string, []string, []string) error {
		if low, err := lowThreads(); err != nil || len(low) != 0 {
			t.Errorf("%d threads of low priority are left: %v", len(low), err)
		}
		return nil
	}, time.Minute, func() {}, "/build", nil, nil)
}
