# Agent Note: Cloud nodes read private modules with a token of their own

Status: implemented

## Problem

`apps` needs `github.com/nsgo-dev/nsgo-voice`, which is private. A cloud node for `yldm-ai/kaji` could build neither the clients nor, in the workspace, the daemon: its [GitHub App token](../bug-fix/2026-12-29-cloud-node-github-app-tokens-follow-the-requested-owner.md) is for one owner at a time, and an installation token never covers two organizations.

## Decision

- **`cloud_pool.read_repos` lists what every node may read**, as `owner/repo`. It needs `cloud_pool.github_app`, and the app has to be installed there with Contents: read.
- **One token for each owner, with Contents: read and nothing else**, whatever the app may do. It exists beside the token of `gh`, which goes on following the work.
- **Git asks a helper for exactly these addresses.** `credential.https://github.com/<owner>/<repo>.helper` calls `git-read` with the owner, which prints the token from a file. An empty helper before it drops those for all of github.com, whose token would be refused. The `go` command fetches modules through Git, so it needs no setting.
- **A repository is listed by the name that Git asks for.** A Go module keeps its path when its repository moves, and Git asks under the old name before GitHub passes it on. The token is requested by the current name, which the API tells for an old one. GitHub does not tell former names, so Kaji cannot add them by itself.
- **A renewal replaces the file of the token only**, in one step. Git's configuration is written when the list changes, or the daemon restarted.
- **What a node opens for work is left out**, because it would get a token there that cannot push.
- **An owner that refuses does not keep the others from their tokens.** The node says what it cannot read, and why, once no token works any more.
- Tokens are renewed, recorded for each node and revoked as the [token for pull requests](2026-12-27-cloud-nodes-open-pull-requests.md) is.

## Alternatives considered

- **Take the list from `go.mod`**: nothing to configure. A pull request that names another private repository of an owner with the app would then open it for the session that builds it.
- **`cloud_pool.projects`**: exists already. It makes a deploy key for each node, needs a sign-in that administers the repository, and clones the whole repository as a project.
- **A token for both owners**: GitHub has none for two installations.
- **Rewrite the addresses with the token in them (`insteadOf`)**: no helper. The token would stand in Git's configuration and in error messages.

## Consequences

- Every session on every node can read the listed repositories.
- The daemon that manages the nodes needs the setting. An installation of the app that covers chosen repositories only has to include them.
- Without `GOPRIVATE`, Go asks its public proxy and checksum database first and so tells them the names of the modules.

## Verification

- `read_repos_test.go` covers tokens for two owners, renewal, a refusal and its end, a failed setup, work that opens a listed repository, and the end of the node. Its scripts run in a real shell, where Git asks for each address.
- `TestGitHubAppToken` checks the request to a stand-in for GitHub.
- Not run: a build on a real node, which needs the setting on the daemon that holds the app's key.
