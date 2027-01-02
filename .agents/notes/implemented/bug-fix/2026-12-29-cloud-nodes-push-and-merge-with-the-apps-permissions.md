# Agent Note: Cloud nodes push and merge with what the GitHub App was granted

Status: implemented

## Problem

A node made for `nsgo-dev/nsgo` could neither push nor merge, although the user's GitHub App was installed there with Contents: write. Each session on it got 403.

- The organization has deploy keys turned off (`deploy_keys_enabled_for_repositories` is false). GitHub refused the node's [deploy key](../feature/2026-12-26-cloud-nodes-take-work-once-an-agent-works.md) with "Validation Failed (HTTP 422)", and Git had no second way to push.
- The [token of the app](../feature/2026-12-27-cloud-nodes-open-pull-requests.md) was made for the right installation, but Kaji always asked for `contents: read`. Whatever the user granted, a node could not merge.
- A token keeps the permissions it was made with, and nothing looked whether the app had others since.

## Decision

- **The app decides what a node may do.** The token has the level that the user granted the app for contents, pull requests, workflows, issues, checks, actions and statuses. Administration, secrets and everything else never go into it. This replaces "a node cannot merge" of the note above; an app with Contents: read keeps it.
- **A deploy key first, the token where there is none.** [The GitHub App replaces deploy keys](../architecture/2027-01-02-the-github-app-replaces-deploy-keys.md) reverses this point: with an app there is no key. At the time: When a key is refused and the token may write, Git on the node goes over HTTPS for that repository, whichever way its address is written. A repository with a working key keeps it, since a key outlasts a daemon that is away.
- **Git asks for the token each time**, through a credential helper that asks `gh`, or reads its file where `gh` is not installed. Sessions that are under way go on with the next token. A helper that somebody set up for github.com stays.
- **The repository that a node was made for decides on the installation.** Others may have come first into the list of its keys.
- **GitHub is asked every five minutes** what the app may do in the node's repositories. A new token is made at once when the installation, its repositories or its permissions differ. No answer changes nothing while the token lasts; an app that is gone is reported at once.
- **`missing` follows.** The sentence about pushing goes once the token opens the repository, and comes back when the app may no longer write there. `tokenPush` in the node's record holds which repositories depend on the token.
- **A refused key says why.** The reasons in GitHub's answer follow its headline.

## Alternatives considered

- **Turn deploy keys on in the organization**: no change here. Each user would have to find out about the setting, and may not be allowed to change it.
- **Push with the token everywhere**: one way less. A daemon that is off for half an hour would stop all pushes, also where a key works.
- **Leave the permissions out of the request**: GitHub then grants all that the app has. An app that is also used for something else would hand its administration to every agent.
- **A setting that lets nodes merge**: the permissions of the app say the same already, in the place where GitHub enforces them.
- **Webhooks of the app**: they report a change at once, but need an address that GitHub reaches, which the daemon's computer does not have.

## Consequences

- Agents on a node can merge where the app has Contents: write. Branch protection still holds for them.
- GitHub refuses a push that changes files in `.github/workflows` unless the app has Workflows: write.
- Where the token pushes, that ends when the daemon was away for longer than the token lasts.
- One node still has one installation. A repository of another owner with deploy keys turned off is named in `missing`.
- Each node costs one request for each of its repositories every five minutes.

## Verification

- `TestNodePushesWithTheToken` takes a node through a refused key, a change of the app's permissions, an outage, a removed app and a key that works at last. `TestGitHubAppToken` covers the requests, `TestGitPushesWithTheCurrentToken` runs the scripts with a real Git, and `TestRefusedDeployKeySaysWhy` the reason.
- The state on the node was read before the change: its token opened `nsgo-dev/nsgo` only, and no key was in use.
