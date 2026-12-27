package localdaemon

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Studio and its bundled CLI use independent release numbers. Desktop releases still number them together.
var backendVersion string

func BundledVersion() string {
	if backendVersion != "" {
		return backendVersion
	}
	if core.App().ID == protocol.StudioAppID {
		return ""
	}
	return core.App().Version
}
