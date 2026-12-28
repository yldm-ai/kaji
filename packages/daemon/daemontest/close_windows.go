package daemontest

import "os"

// askToClose ends this process at once, since Windows has no signal for it.
func askToClose() { os.Exit(1) }
