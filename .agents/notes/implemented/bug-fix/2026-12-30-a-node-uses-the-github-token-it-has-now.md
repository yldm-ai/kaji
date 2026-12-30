# Agent Note: A daemon uses the GitHub token that gh has now

Status: implemented

## Problem

All cloud nodes reported that GitHub does not accept their sign-in, while `gh` and Git on the same nodes worked.

The [tokens of the GitHub App](../feature/2026-12-27-cloud-nodes-open-pull-requests.md) were renewed and delivered half an hour before their end. The daemon on the node did not see them: it asks `go-gh` for the sign-in, whose `config.Read` reads `hosts.yml` once for the life of the process. So a daemon kept the token that was there at its first look, and GitHub refused it within the hour. Looking the sign-in up again after the refusal gave the same token, so `auth.expired` stayed until the daemon was restarted, and then came back.

## Decision

- **`git.GitHubCLIToken` is the one way to ask for the token of `gh` in the daemon.** It reads the files of `gh` again each time (`config.Reload`). The [watch of pull requests](../feature/2026-12-26-pull-request-events.md) and the GitHub target of a rollout use it. Do not call `auth.TokenForHost` directly in a process that goes on running.
- **A refused sign-in is looked up again with each check of the host**, every 30 seconds, until there is another token. Only a read of a repository did that before, and an idle node may have none to read.

## Alternatives considered

- **Restart the node's daemon with each new token**: no change to the code that reads it. It would interrupt sessions twice an hour.
- **Ask `gh auth token` each time**: always current. It starts a process for each lookup, and a node may have no `gh`.
- **Parse `hosts.yml` in Kaji**: no cache. It would repeat what the library knows of environment variables, hosts and the keyring.
- **Renew earlier or more often**: does not help a daemon that never reads the file again.

## Consequences

- A user who signs in to `gh` again on any computer no longer has to restart the daemon.
- Nodes need a daemon with this change. The daemon that holds the app's key does not.

## Verification

- `TestGitHubCLITokenIsTheCurrentOne` replaces the file while the process runs, and fails without the reload. `TestAccessThatEndsIsReported` refuses a token and ends the report with the next one.
