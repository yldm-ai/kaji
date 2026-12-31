//go:build !js

package main

import (
	"fmt"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

// asCommandEnv makes the test binary the command itself.
const asCommandEnv = "KAJI_TEST_AS_COMMAND"

func TestMain(m *testing.M) {
	if os.Getenv(asCommandEnv) != "" {
		main()
		return
	}
	remove, err := daemontest.StandInAgents()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := daemontest.Run(m)
	remove()
	os.Exit(code)
}
