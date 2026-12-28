package localdaemon

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Studio and the phone's app have release numbers of their own, apart from the daemon's. Desktop releases still number them together.
var backendVersion string

// phoneAppID is the ID of the app for iPhone and iPad.
const phoneAppID = "ai.yldm.kaji"

// BundledVersion is the release of the daemon that this app goes with, "" when the build does not say.
func BundledVersion() string {
	if backendVersion != "" {
		return backendVersion
	}
	return bundledVersion(core.App())
}

func bundledVersion(app core.AppInfo) string {
	if app.ID == protocol.StudioAppID || app.ID == phoneAppID {
		return ""
	}
	return app.Version
}
