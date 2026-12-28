package state

import "github.com/nsgo-dev/nsgo/core"

// AppVersion is the app's version for people: all four numbers on the desktop, and "0.2.3 (1936)" on a phone, whose build number stands apart. It is "" where the build has none.
func AppVersion() string {
	info := core.App()
	return versionText(info.Version, info.Build)
}

func versionText(version, build string) string {
	if version == "" || build == "" || build == version {
		return version
	}
	return version + " (" + build + ")"
}
