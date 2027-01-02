# Agent Note: A host keeps write access to every owner it works for

Status: implemented

## Problem

On 2027-01-02 at 15:52 two sessions on one connected host could no longer push to or comment on `yldm-ai/kaji`. It looked as if the renewal of the token had taken permissions away. The app had all of them: a message to a third session on that host named `nsgo-dev/spruce-app`, and the [token follows the work](2026-12-29-cloud-node-github-app-tokens-follow-the-requested-owner.md). An installation token works for one owner, so the host's only write token went to `nsgo-dev`. Ten minutes later a repository of a third owner took it again. Nothing said so: the host was listed as ready, and agents found out from a 403.

## Decision

- **A connected host has one write token for each owner that its work names.** The sign-in of `gh` (`hosts.yml`) keeps the token of the first owner and no longer moves. Each further owner gets a token of its own in `owner/<owner>` of the node's folder, sent as `NodeInstallRequest.OwnerTokens` and renewed like the first. `SupportsOwnerTokens` says that a host can take them.
- **Git chooses by repository.** Kaji's `gitconfig` has a credential helper for each repository of a further owner, as it has for `read_repos`.
- **`gh` chooses in a wrapper.** `gh` has one sign-in for github.com and no hook to choose another. A script goes first on the daemon's PATH and sets `GH_TOKEN` for the owner of the repository that the command names, or else of the current folder. Shell profiles put `~/.local/bin` before everything, so a `gh` that is a plain file there (where Kaji installs it) is renamed to `.gh-kaji` and a link to the script takes its name. `Clear` puts it back. A token or `GH_CONFIG_DIR` from the environment wins, and `gh auth` always sees the real sign-in.
- **A renewal does not take anything away while the old token works.** When the next token could change less in a repository that is still wanted, the host keeps the one it has until 10 minutes before its end, and GitHub is asked again every 5 minutes.
- **Lost access is reported.** The manager remembers what each host could change in which repository. What no token covers any more is a `WARN` in the log, a line in `kaji host credentials`, and the event `auth.reduced` with severity `error`, once until it is back. This also covers hosts with an older Kaji, whose one token still moves.
- **The owners survive a restart of the control computer.** It reads them from the records of `github_token` that have not expired.

## Alternatives considered

- **Move the token back after the other work**: nobody knows when that ends, and two sessions that work at the same time take it from each other.
- **Refuse work for another owner while sessions run**: keeps the one token safe, and blocks work that the app allows.
- **A `GH_CONFIG_DIR` for each session**: needs no wrapper, but the session that failed here worked on `spruce-app` from a worktree of `kaji`, so neither its folder nor its start says which owner it needs.
- **Several accounts in `hosts.yml`**: `gh auth switch` changes the account for the whole computer, which is the same fault again.
- **Put the wrapper only on the PATH of the daemon**: login shells, which Codex uses for every command, put `~/.local/bin` before it.

## Consequences

- An owner that was named once keeps its token on that host for as long as the host is in the fleet and the app is installed there.
- Where a shell profile puts another folder with a `gh` first, such as `/opt/homebrew/bin`, `gh` uses the sign-in of the first owner. Git is right there too.
- Hosts with Windows get no further tokens, as the wrapper needs a POSIX shell. Their token moves as before, with the report.
- Cloud nodes are set up over SSH by `fleet/cloud`. Their Git has [a token for each owner](../architecture/2027-01-02-the-github-app-replaces-deploy-keys.md) too, but their `gh` still has one that moves, and its loss is not reported.

## Verification

- `TestAHostKeepsWriteAccessToEveryOwner` asks real Git for the token of repositories of two owners: after both were named, after a renewal and after a restart of the control computer.
- `TestGHTakesTheTokenOfTheOwnerItIsUsedFor` runs the wrapper with the ways in which `gh` is told a repository, and looks that the program is back after `Clear`.
- `TestATokenThatMayDoLessComesLastAndIsReported` takes the permission away and gives it back. `TestAnOldHostThatLosesAnOwnerIsReported` repeats the failure of 15:52.
- Not run: the new code on the host where it happened, which needs a release on both computers.
