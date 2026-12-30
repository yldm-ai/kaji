package protocol

const (
	// remoteDesktopVersionDesktop is the version of DaemonConfig.RemoteDesktop's default for macOS and Windows computers.
	remoteDesktopVersionDesktop = 1
	// remoteDesktopVersionCloud is the version of DaemonConfig.RemoteDesktop's default for Kaji cloud nodes, so Android/Tinydroid simulators work out of the box.
	remoteDesktopVersionCloud = 2
)

// RemoteDesktopByDefault reports whether the remote desktop of a non-cloud computer with this operating system is on unless somebody switches it off.
func RemoteDesktopByDefault(goos string) bool { return goos == "darwin" || goos == "windows" }

// RemoteDesktopDefaultFor reports whether remote desktop is on by default for this operating system and cloud-node role.
// macOS, Windows, and Kaji cloud nodes default on (cloud nodes for Android/Tinydroid simulators); other Linux hosts stay off unless turned on.
func RemoteDesktopDefaultFor(goos string, cloudNode bool) bool {
	return cloudNode || RemoteDesktopByDefault(goos)
}

// MigrateRemoteDesktop gives a non-cloud config the default of its operating system, once, and reports whether the config changed.
func MigrateRemoteDesktop(c *DaemonConfig, goos string) bool {
	return MigrateRemoteDesktopFor(c, goos, false)
}

// MigrateRemoteDesktopFor gives a config the default of its operating system and cloud-node role, once, and reports whether the config changed.
// Cloud nodes use version 2 so existing cloud nodes migrated under version 1 still receive the on-by-default setting without re-enabling desktop hosts whose user turned it off after version 1.
func MigrateRemoteDesktopFor(c *DaemonConfig, goos string, cloudNode bool) bool {
	if cloudNode {
		if c.RemoteDesktopVersion >= remoteDesktopVersionCloud {
			return false
		}
		c.RemoteDesktop = true
		c.RemoteDesktopVersion = remoteDesktopVersionCloud
		return true
	}
	if c.RemoteDesktopVersion >= remoteDesktopVersionDesktop {
		return false
	}
	c.RemoteDesktop = c.RemoteDesktop || RemoteDesktopByDefault(goos)
	c.RemoteDesktopVersion = remoteDesktopVersionDesktop
	return true
}
