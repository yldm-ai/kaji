package eventhooks

import (
	"os"

	"golang.org/x/sys/unix"
)

// Unread returns how many bytes the reader of the pipe out did not take yet, 0 when out is no pipe or its reader is gone, which the next write then tells.
func Unread(out *os.File) int {
	if info, err := out.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return 0
	}
	fds := []unix.PollFd{{Fd: int32(out.Fd())}}
	if _, err := unix.Poll(fds, 0); err != nil && err != unix.EINTR || fds[0].Revents&unix.POLLERR != 0 {
		return 0
	}
	n, err := unix.IoctlGetInt(int(out.Fd()), unix.TIOCINQ)
	if err != nil {
		return 0
	}
	return n
}
