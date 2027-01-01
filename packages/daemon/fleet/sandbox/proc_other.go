//go:build (!unix || ios || android) && !js

package sandbox

import (
	"os/exec"
	"time"
)

const supported = false

func launch(command []string, _ string) *exec.Cmd { return exec.Command(command[0], command[1:]...) }
func born(int) time.Time                          { return time.Time{} }
func alive(int, time.Time) bool                   { return false }
func killSession(int)                             {}
