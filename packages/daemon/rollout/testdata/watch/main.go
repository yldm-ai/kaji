// Command watch stands in for the kaji command in the test of a watch that renews itself. Its builds come from the files that the test writes, and its only host is this computer, which takes every build.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/rollout"
)

// Set by the linker. fault is what is wrong with this version.
var version, fault string

type node struct{}

func (node) ID() string       { return "local" }
func (node) Name() string     { return "This Mac" }
func (node) Hostname() string { return "studio" }
func (node) Roll(_ context.Context, b rollout.Build, _, _ bool) rollout.Result {
	return rollout.Result{Outcome: rollout.Rolled, Version: b.Version}
}

func main() {
	if slices.Contains(os.Args, "--version") {
		if fault == "version" {
			version = "0.0.0.1"
		}
		fmt.Println("kaji", version, "test")
		return
	}
	dir := os.Args[1]
	log := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "%d %s: %s\n", os.Getpid(), version, fmt.Sprintf(format, args...))
	}
	if slices.Contains(os.Args, "--"+rollout.RehearseFlag) {
		if fault == "rehearsal" {
			fmt.Fprintln(os.Stderr, "it does not know the config")
			os.Exit(1)
		}
		return
	}
	log("started %s", strings.Join(os.Args[1:], " "))
	load := func(commit string) (b rollout.Build, err error) {
		data, err := os.ReadFile(filepath.Join(dir, "offers", commit+".json"))
		if err == nil {
			err = json.Unmarshal(data, &b)
		}
		return b, err
	}
	renewal := &rollout.Renewal{
		Dir: dir, Program: os.Getenv("WATCH_PROGRAM"), Args: os.Args, Version: version, Commit: "commit-" + version, Load: load, Log: log, Trial: 300 * time.Millisecond,
		Changed: func(_ context.Context, _, to string) (bool, error) { return !strings.HasPrefix(to, "same"), nil },
	}
	renewal.Open()
	err := renewal.End(watch(dir, renewal, load, log))
	if err != nil {
		log("%v", err)
		os.Exit(1)
	}
}

func watch(dir string, renewal *rollout.Renewal, load func(string) (rollout.Build, error), log func(string, ...any)) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	lock, err := rollout.Lock(dir)
	if err != nil {
		return err
	}
	defer lock.Release()
	renewal.Begin()
	switch fault {
	case "crash":
		os.Exit(3)
	case "error":
		return errors.New("it cannot reach its hosts")
	}
	r := &rollout.Runner{
		Dir: dir,
		Head: func(context.Context) (string, error) {
			data, err := os.ReadFile(filepath.Join(dir, "head"))
			return string(data), err
		},
		Fetch:   func(context.Context) error { return nil },
		Build:   func(_ context.Context, commit string) (rollout.Build, error) { return load(commit) },
		Nodes:   func(context.Context) ([]rollout.Node, error) { return []rollout.Node{node{}}, nil },
		Renewal: renewal, Log: log,
		Poll: 20 * time.Millisecond, Retry: time.Second, Check: time.Hour,
	}
	return r.Watch(ctx)
}
