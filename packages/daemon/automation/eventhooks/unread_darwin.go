package eventhooks

import "os"

// Unread returns how many bytes the reader of the pipe out did not take yet, 0 when out is no pipe or its reader is gone, which the next write then tells. FIONREAD is always 0 at the end that writes, but the size of that end is what the pipe holds.
func Unread(out *os.File) int {
	info, err := out.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return 0
	}
	return int(info.Size())
}
