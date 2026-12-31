//go:build !js

package server

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestADeletedSessionLeavesNoAllowedApps(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	a, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	d.computerApps.allowOnce(a.ID, "com.example.mail")
	if err := d.sessions.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	if d.computerApps.allowedOnce(a.ID, "com.example.mail") {
		t.Error("the app is still allowed for a session that is gone")
	}
}
