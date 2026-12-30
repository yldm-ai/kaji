package protocol

// remoteDesktopVersion is the version of DaemonConfig.RemoteDesktop's default, on for computers that people sit at since 1.
const remoteDesktopVersion = 1

// RemoteDesktopByDefault reports whether the remote desktop of a computer with this operating system is on unless somebody switches it off. Linux is what servers and Kaji's cloud nodes run, where it stays the user's choice.
func RemoteDesktopByDefault(goos string) bool { return goos == "darwin" || goos == "windows" }

// MigrateRemoteDesktop gives a config the default of its operating system, once, and reports whether the config changed. Every config was saved with the old default, off, so nothing tells who chose that; switching it off afterwards lasts.
func MigrateRemoteDesktop(c *DaemonConfig, goos string) bool {
	if c.RemoteDesktopVersion >= remoteDesktopVersion {
		return false
	}
	c.RemoteDesktop = c.RemoteDesktop || RemoteDesktopByDefault(goos)
	c.RemoteDesktopVersion = remoteDesktopVersion
	return true
}
