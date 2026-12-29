//go:build !android

package selfupdate

import (
	"os"
	"strings"
)

// BootID names the time the computer is up, from one start to the next. It is empty when it is not known.
func BootID() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}
