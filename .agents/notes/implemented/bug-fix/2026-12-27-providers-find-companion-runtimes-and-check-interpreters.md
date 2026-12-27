# Agent Note: Providers find companion runtimes and check interpreters

Status: implemented

## Problem

Node-based agent CLIs such as npm-installed `@openai/codex`, `claude`, `pi`, and `gemini` start with `#!/usr/bin/env node`. On a macOS host whose daemon starts from launchd or SSH without a login shell profile, `codex` can still fail with `env: node: No such file or directory` in four ways:

1. `node` lives in a version manager (`nvm`, `fnm`, `mise`, `asdf`, `nodenv`, `n`, `pnpm`) or a Homebrew keg-only formula (`node@22`), none of which [the daemon's startup PATH](2026-12-26-the-daemon-completes-its-path.md) previously included.
2. The user sets `providers.codex.binary_path` to a version-manager folder or symlinks `codex` on `PATH` to an npm prefix whose `bin` folder is not on `PATH`, so the CLI itself is found but its companion `node` is not on the child process `PATH`.
3. `everyapi-codex` launches `everyapi use codex -- ...` through a shim without inheriting `providers.codex.binary_path` or adding the resolved `codex` binary's companion runtime folder to `PATH`.
4. Provider `Snapshot()` only checked that the executable existed (`exec.LookPath`), so a script whose `#!` interpreter was missing still reported `ready`, letting placement and swarms route turns to a host where every Codex launch failed immediately.

## Decision

- **`toolpath.Augment` discovers common Node version manager and package manager folders from the filesystem** without running a login shell: shim directories for `mise`, `asdf`, and `nodenv`, global bin folders for `pnpm` and `n`, `fnm`'s default alias (or highest installed semver), `nvm`'s `alias/default` chain (or highest installed semver), and Homebrew keg-only `node@*` formulas (highest semver first). Existing `PATH` entries and standard system/Homebrew folders remain first in order.
- **Provider launches, version probes, catalog probes, and `RunEveryAPIShim` append companion runtime directories to `PATH`** (`binaryRuntimeDirs` in `packages/daemon/providers/runtime_path.go`): the resolved binary's own directory plus, when the binary is a symlink into an npm package tree or another `bin` directory, that prefix's `bin` directory. Companion directories are appended only when missing and never reorder existing entries or displace EveryAPI's `ShimDir`.
- **Built-in EveryAPI profiles inherit companion runtime directories from their base provider's `binary_path`** via `LaunchOverride.ExtraPathDirs`, so `everyapi-codex` (and sibling routed profiles) can locate both the configured CLI and its companion `node`.
- **Provider snapshots verify `#!` interpreters without spawning subprocesses.** `shebangInterpreter` reads at most 256 bytes of the executable (cached by `binaryStamp`) and parses direct paths as well as `#!/usr/bin/env [-S] [flags] [VAR=VAL] <interp>`. If the interpreter is missing from the effective `PATH` and companion runtime directories, the snapshot reports `unavailable` with an error naming the missing interpreter and skips version probing. For EveryAPI profiles, the provider is ready as long as at least one candidate on `PATH` has a runnable interpreter, matching [EveryAPI's multi-candidate Codex selection](2026-12-27-everyapi-starts-the-codex-that-is-codex.md).
- **`Registry.Snapshots` does not cache `unavailable` entries that carry an error**, so installing `node` or fixing `PATH` flips the provider to `ready` on the next snapshot without restarting the daemon.

## Alternatives considered

- **Run a login shell during daemon startup**: would pick up arbitrary shell-configured Node managers automatically, but was already rejected in [The daemon completes its own PATH](2026-12-26-the-daemon-completes-its-path.md) because shell profiles can block, prompt, or fail without a terminal.
- **Run `<cli> --version` inside `Snapshot()` to prove the runtime works**: would also detect broken native binaries and scripts that call `node` from inside a shell wrapper rather than a `#!` line. Snapshots are called on hot RPC paths and must never spawn subprocesses or wait on external binaries.
- **Require users to configure `providers.<id>.env.PATH` by hand**: adds no code, but leaves default npm/nvm/fnm/Homebrew `node@*` setups broken on macOS daemons and hides the failure behind a `ready` status until a turn fails.

## Consequences

- Hosts running Codex or other Node-based agents via `nvm`, `fnm`, `mise`, `asdf`, `nodenv`, `pnpm`, `n`, Homebrew `node@*`, `binary_path`, or symlinked npm prefixes find `node` automatically in both direct and EveryAPI launches.
- When `node` is genuinely absent, the provider reports `unavailable` with a clear error instead of accepting routed work and failing mid-turn, and recovers immediately once `node` is installed.
- `toolpath.Augment` inspects a small set of version-manager directories once at daemon startup; a Node installation in an arbitrary custom folder not configured in `binary_path` or `PATH` still requires setting `PATH` or `binary_path`.
- Only `#!` interpreters are checked at snapshot time; a POSIX `#!/bin/sh` wrapper that invokes `node` inside its body still fails only at launch time.

## Verification

- `packages/daemon/toolpath/toolpath_test.go` verifies discovery, alias resolution, semver fallback, and `PATH` ordering for `nvm`, `fnm`, `mise`, `asdf`, `nodenv`, `pnpm`, `n`, and Homebrew keg-only `node@*`.
- `packages/daemon/providers/runtime_path_test.go` covers `#!` parsing, `unavailable` reporting and immediate recovery when `node` is missing/installed, `providers.codex.binary_path` with companion `node` for both `codex` and `everyapi-codex`, symlinked npm prefix resolution, and EveryAPI skipping a broken `codex` for a working one.
