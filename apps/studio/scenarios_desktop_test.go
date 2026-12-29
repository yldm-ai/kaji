//go:build !js && !ios && !android

package main

import (
	"os"
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/internal/uitest/settings"
)

// A scenario starts this program again for the video sessions of a remote desktop.
func init() {
	if hosts.VideoWorker() {
		os.Exit(0)
	}
}

func TestDesktopPet(t *testing.T) { settings.DesktopPet(t) }

func TestRemoteDesktopSharedProcess(t *testing.T) { hosts.RemoteDesktopSharedProcess(t) }
