//go:build !js

package main

import (
	"fmt"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

func TestMain(m *testing.M) {
	remove, err := daemontest.StandInAgents()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := daemontest.Run(m)
	remove()
	os.Exit(code)
}
