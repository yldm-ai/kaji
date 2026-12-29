//go:build !ios

package selfupdate

import "golang.org/x/sys/unix"

// BootID names the time the computer is up, from one start to the next. It is empty when it is not known.
func BootID() string {
	id, _ := unix.Sysctl("kern.bootsessionuuid")
	return id
}
