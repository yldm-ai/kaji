//go:build !js

package server_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

func TestMain(m *testing.M) {
	// Tests that need the discovery of models or the generation of names and drafts run it explicitly, the latter with a fake provider as a Manual list.
	if os.Getenv("KAJI_LIVE_COMPANY") == "1" {
		// That test is about a real agent, which only these two settings keep to itself.
		_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
		_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
		os.Exit(daemontest.Run(m))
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
