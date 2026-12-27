package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var (
	backendPatterns = []string{
		"./packages/protocol/...",
		"./packages/sshtunnel/...",
		"./packages/relay/...",
		"./packages/client/...",
		"./packages/daemon/...",
		"./apps/cli/...",
		"./apps/kaji/tools/kaji-stage/...",
	}
	allPatterns = append(append([]string(nil), backendPatterns...), "./apps/kaji/...")
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("gotest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	repoDir := fs.String("repo", "", "repository root (default: detected via git)")
	scope := fs.String("scope", "backend", "module scope: backend (public modules) or all (includes apps/kaji)")
	affected := fs.Bool("affected", false, "select only packages affected by git changes")
	baseRef := fs.String("base", "origin/main", "git base ref for --affected")
	listOnly := fs.Bool("list", false, "print selected packages and exit without running tests")
	verbose := fs.Bool("v", false, "show selection details and resolved cache/concurrency settings")
	profile := fs.Bool("profile", false, "run with -json and print slowest packages and tests")
	topN := fs.Int("top", 15, "number of slow packages and tests to display with --profile")
	timeout := fs.String("timeout", "15m", "go test timeout (empty to use Go default)")
	capP := fs.Int("p", 0, "override go test -p package concurrency cap (default: GO_TEST_P or auto)")
	capParallel := fs.Int("parallel", 0, "override go test -parallel in-package cap (default: GO_TEST_PARALLEL or auto)")

	// Split optional `--` separator so extra `go test` flags pass through verbatim.
	var ownArgs, extraFlags []string
	for i, a := range args {
		if a == "--" {
			ownArgs = args[:i]
			extraFlags = args[i+1:]
			break
		}
	}
	if ownArgs == nil {
		ownArgs = args
	}
	if err := fs.Parse(ownArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	explicitPkgs := fs.Args()

	root, err := detectRepoRoot(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
		return 1
	}

	if *scope != "backend" && *scope != "all" {
		fmt.Fprintf(os.Stderr, "gotest: invalid --scope %q (want backend or all)\n", *scope)
		return 2
	}

	cacheEnv, env, err := PrepareCacheEnv(root, *scope)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
		return 1
	}
	defer cacheEnv.Cleanup()

	caps := DefaultCaps(*capP, *capParallel)

	patterns := backendPatterns
	if *scope == "all" {
		patterns = allPatterns
	}
	if len(explicitPkgs) > 0 {
		patterns = explicitPkgs
	}

	var targetPkgs []string
	if *affected {
		changed, err := GitChangedFiles(root, *baseRef)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gotest: git changed files: %v\n", err)
			return 1
		}
		if len(changed) == 0 {
			if *verbose {
				fmt.Fprintln(os.Stderr, "gotest: no changed files; 0 affected packages")
			}
			return 0
		}
		allPkgs, err := ListWorkspacePackages(root, env, patterns)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
			return 1
		}
		sel := SelectAffected(root, allPkgs, changed)
		targetPkgs = sel.Packages
		if *verbose {
			fmt.Fprintf(os.Stderr, "gotest: %d changed files -> %d affected packages (all=%v)\n",
				len(changed), len(targetPkgs), sel.All)
			for pkg, files := range sel.Reasons {
				fmt.Fprintf(os.Stderr, "  seed %s <- %s\n", strings.TrimPrefix(pkg, "github.com/yldm-ai/kaji/"), strings.Join(files, ", "))
			}
		}
		if len(targetPkgs) == 0 {
			if *verbose || !*listOnly {
				fmt.Fprintln(os.Stderr, "gotest: no Go packages affected")
			}
			return 0
		}
	} else {
		targetPkgs = patterns
	}

	if *listOnly {
		for _, p := range targetPkgs {
			fmt.Println(p)
		}
		return 0
	}

	if *verbose {
		fmt.Fprintf(os.Stderr, "gotest: GOCACHE=%s -trimpath -p=%d -parallel=%d packages=%d\n",
			cacheEnv.GoCache, caps.Packages, caps.Parallel, len(targetPkgs))
	}

	goArgs := BuildGoTestArgs(caps, *timeout, *profile, extraFlags, targetPkgs)
	started := time.Now()

	cmd := exec.Command("go", goArgs...)
	cmd.Dir = root
	cmd.Env = env

	if !*profile {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitCode()
			}
			fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
			return 1
		}
		return 0
	}

	var stderr bytes.Buffer
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
		return 1
	}
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "gotest: %v\n", err)
		return 1
	}

	report := ParseProfile(stdoutPipe, os.Stderr)
	runErr := cmd.Wait()

	WriteProfileSummary(os.Stdout, report, *topN, "github.com/yldm-ai/kaji/")
	fmt.Fprintf(os.Stdout, "Wall time: %.2fs (-p=%d -parallel=%d -trimpath)\n",
		time.Since(started).Seconds(), caps.Packages, caps.Parallel)

	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

func detectRepoRoot(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("detect git repo root: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
