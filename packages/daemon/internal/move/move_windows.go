package move

import "golang.org/x/sys/windows"

// noReplace leaves out the flag with which os.Rename replaces what is there.
func noReplace(from, to string) (known bool, err error) {
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return true, err
	}
	place, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return true, err
	}
	return true, windows.MoveFileEx(old, place, 0)
}
