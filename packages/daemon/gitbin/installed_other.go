//go:build !darwin && !js

package gitbin

import "os/exec"

func installed() bool {
	_, err := exec.LookPath("git")
	return err == nil
}
