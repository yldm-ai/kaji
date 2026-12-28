//go:build windows

package git

import (
	"os"
	"os/exec"
	"syscall"
)

// linkDirectory points link at the directory target with a symlink, falling back to a directory junction, which needs neither Developer Mode nor administrator rights.
func linkDirectory(target, link string) error {
	if err := os.Symlink(target, link); err == nil {
		return nil
	}
	// exec quotes an argument only for its spaces, but to cmd an & outside quotes ends the command.
	cmd := exec.Command("cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /c mklink /J "` + link + `" "` + target + `"`}
	return cmd.Run()
}

// isLinkMode reports whether a Lstat mode is a link that removal unlinks without touching its target. Go reports a directory junction as an irregular file rather than a symlink.
func isLinkMode(mode os.FileMode) bool { return mode&(os.ModeSymlink|os.ModeIrregular) != 0 }
