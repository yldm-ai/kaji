package daemontest

import (
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/screen/devices"
)

// agentPrograms are the programs of the agents that Kaji knows by itself or from a plugin it ships, and EveryAPI, which starts some of them.
var agentPrograms = []string{"claude", "codex", "opencode", "cursor-agent", "gemini", "kimi", "pi", "omp", "agy", "muse", "fx", "goose", "hermes", "hoplite", "grok", "everyapi"}

// StandInAgents keeps the daemons of the tests, and what they start, from running the agents that are installed on this machine: the first program of each name on the PATH is one that fails at once. The two settings are not enough, since a client that connects asks for the past sessions of every agent and for its usage, for which the daemon starts the agent. It then wrote into the home of a test while that was being removed.
func StandInAgents() (remove func(), err error) {
	for _, name := range []string{"KAJI_PROVIDER_CATALOG_REFRESH", "KAJI_METADATA_GENERATION"} {
		if err := os.Setenv(name, "manual"); err != nil {
			return nil, err
		}
	}
	// Nor do they ask for the phones and simulators of this computer.
	if err := os.Setenv(devices.OffEnv, "off"); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "kaji-test-agents")
	if err != nil {
		return nil, err
	}
	for _, name := range agentPrograms {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			return nil, err
		}
	}
	return func() { _ = os.RemoveAll(dir) }, os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
