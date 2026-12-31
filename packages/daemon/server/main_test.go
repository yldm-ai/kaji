//go:build !js

package server_test

import (
	"flag"
	"fmt"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
	"github.com/yldm-ai/kaji/packages/daemon/workspace/terminal"
)

func TestMain(m *testing.M) {
	// The test binary stands in for the kaji CLI's worker of a terminal, which outlives a daemon.
	if len(os.Args) > 1 && os.Args[1] == "_pty-worker" {
		ptyWorker(os.Args[2:])
		return
	}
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

func ptyWorker(args []string) {
	var opts terminal.WorkerOptions
	fs := flag.NewFlagSet("_pty-worker", flag.ExitOnError)
	fs.StringVar(&opts.SocketPath, "socket", "", "")
	fs.StringVar(&opts.MetaPath, "meta", "", "")
	fs.StringVar(&opts.Cwd, "cwd", "", "")
	fs.StringVar(&opts.Shell, "shell", "", "")
	fs.IntVar(&opts.Rows, "rows", 0, "")
	fs.IntVar(&opts.Cols, "cols", 0, "")
	fs.Func("arg", "", func(a string) error { opts.Args = append(opts.Args, a); return nil })
	_ = fs.Parse(args)
	if err := terminal.RunWorker(opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
