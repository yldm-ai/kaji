# Agent Note: The daemon's subsystems are grouped by what they are about

Status: implemented

## Problem

`packages/daemon` had 75 packages side by side. Their names say what each does, and nothing said which belong together: the seven that build and roll out Kaji stood between the terminal and the trash, and eight about Git and GitHub were spread from `git` to `worktree`. Whoever looked for the place of a new package found none and put it beside the others.

## Decision

- **A subsystem lies in the group of what it is about**: `agents` (sessions, providers and what they are given), `automation` (what starts work without a person, and the services it answers in), `repo` (Git, its hosts, worktrees and review), `workspace` (files, terminals, scripts, ports and deploys of a project), `fleet` (other hosts and the ways to them), `screen` (remote control of screens and devices), `media` (pictures, models, speech and pages to share), `system` (the daemon's own process and computer) and `release` (building, publishing and installing Kaji).
- **A group is only a directory.** It holds no Go files, sets no rule about imports, and package names stay as they were. So a move changes import lines and nothing else.
- **Five packages stay outside**: `server`, which puts the subsystems together, `store` and `config`, on which nearly all of them build, `daemontest` for tests in other modules, and `plugins`.
- **Helpers that only the daemon's packages import are in `internal`**, now also `cronwake`, `gitbin`, `proxyenv`, `stdiorpc` and `trash`. One that a client or the CLI imports too stays in a group, because Go would close it to them.
- **`server` and `plugins` keep their paths for the versions that are installed.** A daemon that builds a newer commit sets its version with `-X github.com/yldm-ai/kaji/packages/daemon/server.Version`, and the linker says nothing when that variable is somewhere else. The directory of plugins is fetched from `packages/daemon/plugins/directory.yaml` on `main`.

`TestSubsystemsAreGrouped` refuses a package beside the groups.

## Alternatives considered

- **Everything into `packages/daemon/internal`**, since most of it is private to the daemon: the clients, the CLI and the tests of `client` import 40 of the packages, and those would stay outside as an unsorted rest.
- **A module per group**: it separates no versions, as `go.work` chooses one for all, and each would need its own `go.mod` and `go.sum` to keep.
- **Split `server`, `session` and `state` in the same move**: these are large because of their code, not because of where they lie. Taking them apart changes which code may see what, and a move that can be checked by the compiler alone would no longer be one.
- **Move `server` too and leave a copy of its version variables behind**: two places for one version, only to have a path that looks better.

## Consequences

- A branch from before the move gets its changes to moved files by Git's rename detection. New files that it adds, and new imports, need the new path.
- A `kaji rollout watch` from before the move finds none of the moved packages in its table of long tests, so it runs the tests of each in one part instead of several until it has updated itself. It checks and builds the commit all the same.

## Verification

All modules of the backend and all clients vet and build. The tests of the backend, the CLI and the client ran on the moved packages.
