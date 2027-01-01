//go:build !js

// Package childenv is the environment of the programs that the daemon starts for agents.
package childenv

import (
	"os"
	"slices"
	"strings"
)

// Environ returns the daemon's environment without the passwords that open the daemon, which an agent, its MCP servers and an installer must not inherit.
func Environ() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "KAJI_PASSWORD" || name == "PASEO_PASSWORD"
	})
}
