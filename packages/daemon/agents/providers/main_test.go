package providers

import (
	"fmt"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

func TestMain(m *testing.M) {
	// A program that a test starts from this one looks for the agents of that test, and does not come back to remove any.
	for _, helper := range []string{"KAJI_EVERYAPI_SHIM_TEST", "KAJI_PROVIDER_HELPER_MODE", "KAJI_CLAUDE_SESSION_HELPER"} {
		if os.Getenv(helper) != "" {
			os.Exit(m.Run())
		}
	}
	// The version of a program is read in the background, where a test that found an installed agent does not wait for it. The agent then wrote into the home of the test that ran by then.
	remove, err := daemontest.StandInAgents()
	if err == nil {
		// Tests here are about the discovery of models.
		err = os.Unsetenv("KAJI_PROVIDER_CATALOG_REFRESH")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := daemontest.Run(m)
	remove()
	os.Exit(code)
}
