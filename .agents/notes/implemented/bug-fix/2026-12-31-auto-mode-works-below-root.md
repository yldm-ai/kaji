# Agent Note: Auto mode works in workspaces below /root

Status: implemented

## Problem

The static policy of the auto mode counted `/root` among the system directories, where only the user may approve a write. A daemon that runs as root has its home there, and with it every workspace and worktree that Kaji makes. Each edit and each redirection into a file of the workspace was asked for with the reason `system_path`, before the model reviewer saw it. On such a host Claude Code also has no full access, so none of its modes could write without a person.

Found on 2026-12-31 on a WSL2 host: a session with Claude Code and one with Antigravity both waited in auto mode for `go test ./... && hostname > host.txt` in their own folder.

## Decision

- **A write that really ends in a workspace below `/root` is judged like one in any other workspace** (`isRootHomePathResolved`). Credentials still ask, and `.git` and the configuration of agents still go to the reviewer.
- **Everything else in `/root` still asks**, also through a link that leads out of the workspace.
- **`/root` itself, or a folder around it, is no such workspace.** It would open the shell and login files of root.
- **The system directories have no such exception.** A workspace in `/etc` asks as before.

## Alternatives considered

- **Take `/root` off the list**: less code. Writes beside the workspace, such as to `/root/.bashrc`, would then be up to the model reviewer.
- **Except the home of the user the daemon runs as**: covers a home elsewhere. Only `/root` is on the list, so there is nothing else to except.
- **Full access on such hosts**: Claude Code refuses it for root, and it skips the review altogether.

## Consequences

- A session whose workspace is `/root` itself asks for every write, as before.

## Verification

`TestWritesBelowTheHomeOfRoot` has the writes that pass and the ways around it that do not.

By hand on 2026-12-31 on the same host, with an isolated daemon built from this change and the environment of the service: one session with Claude Code and two with Antigravity, all in auto mode, fixed a failing test in a folder below `/root` and wrote the file without an approval by a person. Before, each of the two agents waited with `system_path`.
