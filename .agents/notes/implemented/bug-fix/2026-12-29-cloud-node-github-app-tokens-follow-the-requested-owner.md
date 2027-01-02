# Agent Note: Cloud node GitHub App tokens follow the requested owner

Status: implemented

## Problem

A cloud node could keep a token from the installation of its original repository after work opened a repository owned by another organization. GitHub then let the agent read the second repository but returned 403 for writes, even when that organization's installation granted Contents: write and Pull requests: write. Installation discovery also accepted the first readable installation in the request, so a readable installation could hide a later writable one.

The first fix chose the installation, but work for `librefang/librefang` still got 403. The token on the node listed `yldm-ai/kaji` alone:

- The daemon that owns the node had projects of `yldm-ai` only. An owner without a project there was [not known](2026-12-28-a-cloud-node-opens-the-repositories-its-work-names.md), so the repository was ignored without a word, although the app was installed on it.
- Between two writable installations the one with more repositories on the node won, not the one that was asked for.
- A repository that the node opened already was skipped, so a token that had moved to another owner never came back.

## Decision

- **The requested owner selects the token installation.** When work gives a node access to a repository owned by another account, the node record remembers that repository. Token refresh puts it first, so the app token is minted from that owner's installation. Repositories under the node's original owner keep their existing order.
- **An installation of the app makes its owner known.** Whoever installs the app on an account says that nodes may work there. `AppOwners` lists the accounts, without suspended ones, and remembers them for 5 minutes. The computer's GitHub account still has to administer the repository, and the work still has to name it as `owner/repo`.
- **A writable installation wins discovery.** `FindAccess` gathers the installations for every requested repository and prefers one with Pull requests: write and Contents: write, then one with valid read contents. Between equal ones the order of the request decides, and the number of repositories does not count.
- **Work moves the token back.** When work names or is placed for a repository that the node opens already, the token goes to its owner. When a text names repositories of several owners, the first one counts.
- **A node gets access only for work that it takes.** Placement used to move the token before it asked the node, so a node without room, without the agent or with another label kept a token that its running sessions could not use. Now `Prepare` installs tools only, and `OpenProject` gives the access and moves the token once the node has reserved room. A node that lacks the project, or that Git there cannot fetch without the new token (`ReadsAfterOpening`), gets it before it is asked a second time, because it cannot answer without. By then it has said that it takes work.
- **A renamed repository is asked for by its new name.** GitHub passes on whatever names an old one, except in the request for a token, which it refuses as a whole. Then one renamed repository would keep the node without a token for all of them. `FindAccess` sees the redirect to the ID of the repository, and `IssueToken` learns the current name with a token for that ID, which it ends at once.
- **One node still has one active GitHub token.** Changing owners causes a refresh and the new token covers only repositories in its selected installation. Deploy keys and the existing `missing` reporting continue to handle repositories outside that installation.

## Alternatives considered

- **Keep the first installation.** It preserves the old token scope, but is the direct cause of cross-organization 403s.
- **Always prefer the node's original repository.** It works for the initial clone but leaves later work in another organization on the wrong installation.
- **Open a repository by its bare name** ("the librefang pull requests"): people write that. But a passing mention would take the token away from the owner that the node works for.
- **Give one node a token per installation.** Connected hosts [have them since](2027-01-02-a-host-keeps-write-access-to-every-owner.md). It would avoid refreshes, but `gh` and the node's credential helper expose one GitHub sign-in, so it would require a wider credential-routing change.

## Consequences

- Work for `librefang` can select installation `198774752` after a node was created for `nsgo-dev`, and the next `gh` token can write when the app grants it.
- A node that alternates between organizations refreshes its token as the requested owner changes; work under the previous owner waits for that owner to be requested again.
- A message to a session that runs on the node already moves the token only when it names a repository. A session whose owner lost the token to later work gets it back that way.
- Installation discovery no longer settles on a read-only installation when a requested repository has a writable one.

## Verification

- `TestTokenIsForTheRepositoryOfTheNode` covers the persisted owner preference.
- `TestGitHubAppToken` covers preferring a writable installation over an earlier read-only installation and the permissions sent to GitHub.
- `go test ./packages/daemon/fleet/cloud ./packages/daemon/store` passes.
- `TestTokenFollowsTheOwnerOfTheWork` moves the token to another owner and back, and `TestAppOwners` covers the list of accounts. `TestWorkForACloudNodeOpensTheRepositoriesItNames` names a repository of an owner without a project.
- `TestACloudNodeGetsAccessOnlyForWorkThatItTakes` places work on a full node, which opens nothing until it has room. `TestGitHubAppToken` renames a repository. Its server redirects the old name and refuses it in the request for a token. That GitHub does so was not tried with a renamed repository.
- Live on the node of the failed work: `gh api installation/repositories` listed `yldm-ai/kaji` alone, and `librefang/librefang` once the daemon that owns the node knew the owner through a project. This is not a run of the new code, which needs that daemon to have it.
- The `permissions` of `GET /repos/{owner}/{repo}` do not tell what an app token may do: they were all false for a repository that the token opened.
- Live GitHub API inspection confirmed app `kaji-ade` has installations `198774752` for `librefang` and `198813396` for `nsgo-dev`, both with Contents: write and Pull requests: write. A live write probe is recorded with the task verification.
