//go:build darwin && !ios

package selfupdate

import (
	"errors"
	"log/slog"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	utilityPriority    = 20    // of threads that macOS uses for work nobody waits for; background work has 4
	threadExtendedInfo = 5     // THREAD_EXTENDED_INFO
	startOverride      = 0x40  // BSDTHREAD_CTL_QOS_OVERRIDE_START
	defaultClass       = 0x8ff // QOS_CLASS_DEFAULT as a pthread_priority_t: the priority of other threads, 31
)

// extendedInfo is thread_extended_info of mach/thread_info.h.
type extendedInfo struct {
	_        [2]uint64
	_        [5]int32
	priority int32
	_        [2]int32
	_        [64]byte
}

var libSystem struct {
	self    *uint32
	threads func(task uint32, list **uint32, n *uint32) int32
	info    func(thread uint32, flavor int32, info *extendedInfo, n *uint32) int32
	// control is what pthread_override_qos_class_start_np calls. That one wants a pthread, which a thread does not have before it ran for the first time.
	control func(command uintptr, thread uint32, class, owner uintptr) int32
}

var loadLibSystem = sync.OnceValue(func() error {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	for name, fn := range map[string]any{
		"task_threads":    &libSystem.threads,
		"thread_info":     &libSystem.info,
		"__bsdthread_ctl": &libSystem.control,
	} {
		sym, err := purego.Dlsym(lib, name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(fn, sym)
	}
	self, err := purego.Dlsym(lib, "mach_task_self_")
	if err != nil {
		return err
	}
	libSystem.self = *(**uint32)(unsafe.Pointer(&self))
	return nil
})

// lowThreads returns the threads of this process that get no processor time while the computer is busy. Its callers are about to replace the program, so the list is never freed.
func lowThreads() ([]uint32, error) {
	if err := loadLibSystem(); err != nil {
		return nil, err
	}
	var list *uint32
	var n uint32
	if libSystem.threads(*libSystem.self, &list, &n) != 0 {
		return nil, errors.New("task_threads failed")
	}
	var low []uint32
	for _, thread := range unsafe.Slice(list, n) {
		var info extendedInfo
		size := uint32(unsafe.Sizeof(info) / 4)
		if libSystem.info(thread, threadExtendedInfo, &info, &size) == 0 && info.priority <= utilityPriority {
			low = append(low, thread)
		}
	}
	return low, nil
}

// raiseThreads lifts the threads of low priority to that of all others. macOS replaces the program only after every other thread has ended, for which each needs the processor once more. FSEvents leaves idle threads of the system behind whose priority is so low that a busy computer does not run them for minutes. Nobody answers for the daemon in the meantime.
func raiseThreads() {
	low, err := lowThreads()
	if err != nil {
		slog.Warn("the threads of the daemon keep their priority", "error", err)
		return
	}
	for _, thread := range low {
		// It fails for a thread that ended meanwhile, which holds up nothing. The owner is only a number that tells overrides apart.
		libSystem.control(startOverride, thread, defaultClass, 1)
	}
}
