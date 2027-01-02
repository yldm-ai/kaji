//go:build !js

// Package devices finds the phones, tablets and emulators attached to this computer and operates their screens for the remote desktop.
package devices

import (
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// listFor is how long a list is taken as current: every input of a session asks for it.
const listFor = 3 * time.Second

// device is an attached device.
type device interface {
	remotedesktop.DeviceScreen
	// key tells the device from every other, also after it was detached and attached again.
	key() string
	name() string
	// size is the screen in pixels as it was turned when last seen.
	size() (w, h int)
	// buttons are those Press knows, which stay the same.
	buttons() []string
}

// Attached are the devices attached to this computer.
type Attached struct {
	list func() []device
	// Simulators are the installed ones, nil in tests that need none.
	Simulators *Simulators

	mu       sync.RWMutex
	ids      map[string]int
	byID     map[int]device
	shown    []protocol.RemoteDisplay
	shownDev []device
	listed   time.Time
}

// OffEnv, set to "off", keeps a daemon from looking for devices. The daemons of tests have it: a run starts hundreds, and each would ask the simulators of the computer, which answer one caller at a time.
const OffEnv = "KAJI_ATTACHED_DEVICES"

// New returns the Android devices and emulators adb knows, Tinydroid (Linux x86-64; reported as unsupported elsewhere), and, on a Mac, the booted iOS simulators, which kaji, the command line program, operates.
func New(kaji, home string) *Attached {
	if os.Getenv(OffEnv) == "off" {
		a := newAttached(func() []device { return nil })
		a.Simulators = newSimulators(a)
		return a
	}
	android := newADB()
	avds := namedMaker{"avd:", newAVDs(android, home)}
	td := namedMaker{"tinydroid:", newTinydroid(android, home)}
	// A device that a daemon before this one started may have written ever since.
	logsIn(home).trim()
	if runtime.GOOS != "darwin" {
		a := newAttached(android.devices)
		a.Simulators = newSimulators(a, avds, td)
		return a
	}
	ios := newSimctl(kaji)
	a := newAttached(func() []device {
		sims := make(chan []device, 1)
		go func() { sims <- ios.devices() }()
		return append(android.devices(), <-sims...)
	})
	a.Simulators = newSimulators(a, namedMaker{"ios:", iosMaker{ios}}, avds, td)
	return a
}

func newAttached(list func() []device) *Attached {
	return &Attached{list: list, ids: map[string]int{}, byID: map[int]device{}}
}

// Displays lists the attached devices.
func (a *Attached) Displays() []protocol.RemoteDisplay {
	a.mu.RLock()
	if !a.listed.IsZero() && time.Since(a.listed) <= listFor {
		out := make([]protocol.RemoteDisplay, len(a.shown))
		for i, d := range a.shown {
			d.Width, d.Height = a.shownDev[i].size()
			out[i] = d
		}
		a.mu.RUnlock()
		return out
	}
	a.mu.RUnlock()

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listed.IsZero() || time.Since(a.listed) > listFor {
		clear(a.byID)
		a.shown = a.shown[:0]
		a.shownDev = a.shownDev[:0]
		for _, d := range a.list() {
			id, ok := a.ids[d.key()]
			if !ok {
				id = protocol.FirstDeviceDisplayID + len(a.ids)
				a.ids[d.key()] = id
			}
			a.byID[id] = d
			_, hasADB := d.(remotedesktop.ADBDevice)
			a.shown = append(a.shown, protocol.RemoteDisplay{ID: id, Scale: 1, Name: d.name(), Buttons: d.buttons(), ADB: hasADB})
			a.shownDev = append(a.shownDev, d)
		}
		a.listed = time.Now()
	}
	out := make([]protocol.RemoteDisplay, len(a.shown))
	for i, d := range a.shown {
		d.Width, d.Height = a.shownDev[i].size()
		out[i] = d
	}
	return out
}

// Screen returns a device of the last list.
func (a *Attached) Screen(id int) remotedesktop.DeviceScreen {
	a.mu.RLock()
	d, ok := a.byID[id]
	a.mu.RUnlock()
	if ok {
		return d
	}
	return nil
}

// displayOf returns the display ID of the attached device with key, 0 while it is not attached.
func (a *Attached) displayOf(key string) int {
	for range 2 {
		a.Displays()
		a.mu.RLock()
		for id, d := range a.byID {
			if d.key() == key {
				a.mu.RUnlock()
				return id
			}
		}
		a.mu.RUnlock()
		// It may have come after the list was made.
		a.forget()
	}
	return 0
}

// forget has the next call list the devices anew.
func (a *Attached) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.listed = time.Time{}
}
