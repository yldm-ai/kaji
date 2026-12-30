//go:build !js && !ios && !android

// Package daemontest is for test binaries that stand in for a Kaji daemon.
package daemontest

import (
	"os"
	"strconv"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

// processEnv names the test process to all that it starts. Not a KAJI_ name, since the trial of a build drops those.
const processEnv = "TEST_DAEMON_ENDS_WITH"

const (
	// look is how often a process looks whether its test is still there.
	look = 500 * time.Millisecond
	// closing is how long a daemon has to close by itself.
	closing = 10 * time.Second
)

// EndWithTests ends the daemons and terminal workers of a test with it. They are detached and outlive who started them, so one that a test did not stop would run on this computer for good: the test process may have been killed, or have given up on a daemon that came up later. TestMain calls it first. The test process gives its ID to what it starts, and what runs with one ends once that process is gone.
func EndWithTests() {
	pid, _ := strconv.Atoi(os.Getenv(processEnv))
	if pid <= 0 {
		_ = os.Setenv(processEnv, strconv.Itoa(os.Getpid()))
		return
	}
	go func() {
		for control.ProcessAlive(pid) {
			time.Sleep(look)
		}
		askToClose()
		time.Sleep(closing)
		os.Exit(1)
	}()
}
