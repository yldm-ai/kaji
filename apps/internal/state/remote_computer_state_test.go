package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRemoteComputerState(t *testing.T) {
	device := []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID}}
	for _, c := range []struct {
		name string
		st   *protocol.RemoteDesktopStatus
		want RemoteComputerState
	}{
		{"no answer", nil, RemoteComputerUnknown},
		{"a computer", &protocol.RemoteDesktopStatus{Supported: true, Enabled: true}, RemoteComputerReady},
		{"a computer that is off", &protocol.RemoteDesktopStatus{Supported: true}, RemoteComputerOff},
		{"a server", &protocol.RemoteDesktopStatus{Enabled: true}, RemoteComputerNoScreen},
		{"a server that is off", &protocol.RemoteDesktopStatus{}, RemoteComputerNoScreen},
		{"a server with a simulator", &protocol.RemoteDesktopStatus{Enabled: true, Simulators: true, ScreenPermission: protocol.RemoteDesktopPermDenied}, RemoteComputerSimulators},
		{"a server with a simulator that is off", &protocol.RemoteDesktopStatus{Simulators: true}, RemoteComputerOff},
		{"a server of an older version with a device", &protocol.RemoteDesktopStatus{Enabled: true, Displays: device}, RemoteComputerSimulators},
	} {
		got := remoteComputerState(c.st)
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if listed := (RemoteComputer{State: got}).Connectable(); !listed {
			t.Errorf("%s is in reach and not listed", c.name)
		}
	}
	if (RemoteComputer{State: RemoteComputerOffline}).Connectable() {
		t.Error("a computer out of reach is offered")
	}
}

// A server whose remote control is off still says that simulators are all it has.
func TestOnlySimulators(t *testing.T) {
	for _, c := range []struct {
		name string
		st   *protocol.RemoteDesktopStatus
		want bool
	}{
		{"no answer", nil, false},
		{"a Mac with simulators", &protocol.RemoteDesktopStatus{Supported: true, Simulators: true}, false},
		{"a server with Tinydroid that is off", &protocol.RemoteDesktopStatus{Simulators: true}, true},
		{"a server", &protocol.RemoteDesktopStatus{Enabled: true}, false},
	} {
		if got := onlySimulators(c.st); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
