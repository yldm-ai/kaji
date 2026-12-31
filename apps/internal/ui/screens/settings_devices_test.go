//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDevicesAreOnTheHostsClock lists a device that connected five minutes ago to hosts whose clocks are off.
func TestDevicesAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			since := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			r := fakehost.Start(t, nil, connectedDevicesSection, fakehost.RealTime())
			r.SetClock(ahead)
			r.Post(func() {
				r.State.ConnectedClients.Set([]protocol.ConnectedClient{{SessionID: "phone", Name: "Phone", ConnectedAt: since}})
			})
			r.WaitFor("id:device-row-phone", 5*time.Second)
			if !r.Exists("id:device-row-phone >> text:/5m/") {
				t.Error("the device does not say five minutes")
			}
		})
	}
}
