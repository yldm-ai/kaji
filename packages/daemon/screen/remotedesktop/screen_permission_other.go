//go:build !darwin || ios

package remotedesktop

import "github.com/yldm-ai/kaji/packages/protocol"

// ScreenPermission says that this platform asks for no grant to record the screen.
func ScreenPermission() string { return protocol.RemoteDesktopPermNotNeeded }
