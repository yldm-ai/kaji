//go:build !js

package devices

import (
	"testing"
)

func TestPass25ParseSimulatorsParity(t *testing.T) {
	// Escaped quotes, unicode, null fields, extra metadata, non-iOS runtimes, and sorting.
	raw := []byte(`{
		"extra": {"nested": [1, 2, true, null, "skip"]},
		"devices": {
			"com.apple.CoreSimulator.SimRuntime.watchOS-27-0": [
				{"udid": "W1", "name": "Watch", "state": "Booted", "deviceTypeIdentifier": "watch"}
			],
			"com.apple.CoreSimulator.SimRuntime.iOS-27-0": [
				{"udid": "U2", "name": "iPhone \"Pro\"\u0020Max", "state": "Booted", "deviceTypeIdentifier": "com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro-Max", "isAvailable": true},
				{"udid": "U1", "name": "iPad Mini", "state": "Booted", "deviceTypeIdentifier": null},
				{"udid": "U3", "name": "Off Phone", "state": "Shutdown", "deviceTypeIdentifier": "iphone"}
			],
			"com.apple.CoreSimulator.SimRuntime.iOS-26-4": null
		}
	}`)
	got, err := parseSimulators(raw)
	if err != nil {
		t.Fatalf("parseSimulators: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d simulators, want 2: %+v", len(got), got)
	}
	if got[0].UDID != "U1" || got[0].Name != "iPad Mini" || got[0].Type != "" {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[1].UDID != "U2" || got[1].Name != `iPhone "Pro" Max` {
		t.Fatalf("got[1] = %+v", got[1])
	}

	installed := parseInstalledSims(raw)
	if len(installed) != 3 {
		t.Fatalf("parseInstalledSims: got %d, want 3: %+v", len(installed), installed)
	}

	if _, err := parseSimulators([]byte(`{"devices":`)); err == nil {
		t.Fatal("expected error for truncated JSON")
	}
	if _, err := parseSimulators([]byte(`{"devices":{}} trailing`)); err == nil {
		t.Fatal("expected error for trailing garbage")
	}
}
