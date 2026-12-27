package localdaemon

import "github.com/nsgo-dev/nsgo/core"

// Studio and its bundled CLI use independent release numbers. Desktop releases still number them together.
var backendVersion string

func BundledVersion() string {
	if backendVersion != "" {
		return backendVersion
	}
	if core.App().ID == "dev.yldm.kaji.studio" {
		return ""
	}
	return core.App().Version
}
