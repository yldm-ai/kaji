package localdaemon

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// backendVersion is the daemon's release that a client with release numbers of its own is built with. Only Kaji Desktop is numbered together with the daemon.
var backendVersion string

// desktopAppID is the ID of Kaji Desktop. Its development copies have it as a prefix.
const desktopAppID = "dev.yldm.kaji"

// BundledVersion is the release of the daemon that this app goes with, "" when the build does not say.
func BundledVersion() string {
	if backendVersion != "" {
		return backendVersion
	}
	return bundledVersion(core.App())
}

func bundledVersion(app core.AppInfo) string {
	if app.ID == desktopAppID || strings.HasPrefix(app.ID, desktopAppID+".") {
		return app.Version
	}
	return ""
}
