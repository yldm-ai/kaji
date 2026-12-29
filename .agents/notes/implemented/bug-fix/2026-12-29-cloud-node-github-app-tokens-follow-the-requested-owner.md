# Agent Note: Cloud node GitHub App tokens follow the requested owner

Status: implemented

## Problem

A cloud node could keep a token from the installation of its original repository after work opened a repository owned by another organization. GitHub then let the agent read the second repository but returned 403 for writes, even when that organization's installation granted Contents: write and Pull requests: write. Installation discovery also accepted the first readable installation in the request, so a readable installation could hide a later writable one.

## Decision

- **The requested owner selects the token installation.** When work gives a node access to a repository owned by another account, the node record remembers that repository. Token refresh puts it first, so the app token is minted from that owner's installation. Repositories under the node's original owner keep their existing order.
- **A writable installation wins discovery.** `FindAccess` gathers the installations for every requested repository, prefers one with Pull requests: write and Contents: write, then one with valid read contents and then the installation covering more requested repositories. The original request order remains the tie-breaker.
- **One node still has one active GitHub token.** Changing owners causes a refresh and the new token covers only repositories in its selected installation. Deploy keys and the existing `missing` reporting continue to handle repositories outside that installation.

## Alternatives considered

- **Keep the first installation.** It preserves the old token scope, but is the direct cause of cross-organization 403s.
- **Always prefer the node's original repository.** It works for the initial clone but leaves later work in another organization on the wrong installation.
- **Give one node a token per installation.** It would avoid refreshes, but `gh` and the node's credential helper expose one GitHub sign-in, so it would require a wider credential-routing change.

## Consequences

- Work for `librefang` can select installation `198774752` after a node was created for `nsgo-dev`, and the next `gh` token can write when the app grants it.
- A node that alternates between organizations refreshes its token as the requested owner changes; work under the previous owner waits for that owner to be requested again.
- Installation discovery no longer settles on a read-only installation when a requested repository has a writable one.

## Verification

- `TestTokenIsForTheRepositoryOfTheNode` covers the persisted owner preference.
- `TestGitHubAppToken` covers preferring a writable installation over an earlier read-only installation and the permissions sent to GitHub.
- `go test ./packages/daemon/cloud ./packages/daemon/store` passes.
- Live GitHub API inspection confirmed app `kaji-ade` has installations `198774752` for `librefang` and `198813396` for `nsgo-dev`, both with Contents: write and Pull requests: write. A live write probe is recorded with the task verification.
