//go:build !android

package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
)

// runCommand hands args to the bundled kaji command when they are one, such as "status" or "run --provider claude". The packages for Linux put the app on PATH as kaji, which is the name of the command everywhere else.
func runCommand(args []string) bool {
	if !isCommand(args) {
		return false
	}
	cli := localdaemon.BundledCLI()
	if cli == "" {
		return false
	}
	err := syscall.Exec(cli, append([]string{"kaji"}, args...), os.Environ())
	fmt.Fprintln(os.Stderr, "kaji:", err)
	os.Exit(1)
	return true
}

// isCommand tells a command from what a desktop opens the app with, which are links, paths and flags of the app itself.
func isCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch first := args[0]; first {
	case "-h", "--help", "-v", "--version":
		return true
	case "", ".", "..":
		return false
	default:
		return !strings.HasPrefix(first, "-") && !strings.ContainsAny(first, "/:")
	}
}
