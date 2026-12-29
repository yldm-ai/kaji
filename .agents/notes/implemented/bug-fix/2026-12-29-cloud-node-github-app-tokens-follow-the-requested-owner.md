# Agent Note: Cloud node GitHub App tokens follow the requested owner

Status: implemented

## Problem

A cloud node could keep a token from the installation of its original repository after work opened a repository owned by another organization. GitHub then let the agent read the second repository but returned 403 for writes, even when that organization's installation granted Contents: write and Pull requests: write. Installation discovery also accepted the first readable installation in the request, so a readable installation could hide a later writable one.

Remembering the requested repository was not enough for `librefang`:

- The daemon with the app had no project of that owner, so [the repositories that work named](2026-12-28-a-cloud-node-opens-the-repositories-its-work-names.md) were ignored without a word. No node ever asked for the installation.
- Between two writable installations, the one that covered more repositories of the node won over the requested one.
- The requested repository was remembered only when the node got access to it. Later work in a repository that the node had already left the token with the other owner.

## Decision

- **The requested owner selects the token installation.** When work gives a node access to a repository owned by another account, the node record remembers that repository. Token refresh puts it first, so the app token is minted from that owner's installation. Repositories under the node's original owner keep their existing order.
- **An installation of the app makes its owner known.** The user installs the app where nodes are to work, so work may name repositories of these accounts without a project of theirs on the daemon's computer. The GitHub account of that computer still has to administer the repository.
- **Each piece of work turns the token.** Work in a repository that the node has already turns the token to its owner too. When a text names several repositories, the first one that the node can open decides.
- **A writable installation wins discovery, then the order.** `FindAccess` gathers the installations for every requested repository and prefers one with Pull requests: write and Contents: write, then one with valid read contents. Between equals the first requested repository decides, however many repositories another installation covers.
- **One node still has one active GitHub token.** Changing owners causes a refresh and the new token covers only repositories in its selected installation. Deploy keys and the existing `missing` reporting continue to handle repositories outside that installation.

## Alternatives considered

- **Keep the first installation.** It preserves the old token scope, but is the direct cause of cross-organization 403s.
- **Always prefer the node's original repository.** It works for the initial clone but leaves later work in another organization on the wrong installation.
- **Prefer the installation that covers more repositories.** One token then serves more of the node, but it leaves out the one repository that work needs now.
- **Give one node a token per installation.** It would avoid refreshes, but `gh` and the node's credential helper expose one GitHub sign-in, so it would require a wider credential-routing change.

## Consequences

- Work for `librefang` can select installation `198774752` after a node was created for `nsgo-dev`, and the next `gh` token can write when the app grants it.
- A node that alternates between organizations refreshes its token as the requested owner changes; work under the previous owner waits for that owner to be requested again.
- Installation discovery no longer settles on a read-only installation when a requested repository has a writable one.

## Verification

- `TestTokenIsForTheRepositoryOfTheNode` covers the persisted owner preference.
- `TestTokenFollowsTheWork` covers turning the token to another owner and back, also for repositories that the node has already. `TestAppOwners` covers an outage of GitHub.
- `TestWorkForACloudNodeOpensTheRepositoriesItNames` names a repository of an owner without a project here.
- `TestGitHubAppToken` covers the requested repository against an installation with more of them, the list of installations, preferring a writable installation over an earlier read-only installation and the permissions sent to GitHub.
- `go test ./packages/daemon/cloud ./packages/daemon/store` passes.
- Live, with tokens made by this code and the app's own key, for a node that has two `yldm-ai` repositories: before the change the token was for installation `198331627` and a write to `librefang/librefang` got 403, also once that repository was first in the list. After it the token is for `198774752`, and `kaji-ade[bot]` pushed a branch, opened [a pull request](https://github.com/librefang/librefang/pull/8969) and commented there.
- Not run: the same through a daemon and a node at a real cloud.
