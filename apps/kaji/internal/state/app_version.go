package state

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// AppVersion is the app's version for people: all four numbers on the desktop, and "0.2.2 (104)" on a phone, whose build number stands apart. It is "" where the build has none.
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

// appRelease is the release the app is from, in the four numbers that a daemon's releases have too, also on a phone.
func appRelease() string {
	info := core.App()
	return releaseText(info.Version, info.Build)
}

func releaseText(version, build string) string {
	if _, err := strconv.ParseUint(build, 10, 32); err != nil || strings.Count(version, ".") != 2 {
		return version
	}
	return version + "." + build
}
