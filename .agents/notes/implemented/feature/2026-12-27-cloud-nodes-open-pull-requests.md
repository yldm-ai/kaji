# Agent Note: Cloud nodes open pull requests with a token of the user's GitHub App

Status: implemented

## Problem

A cloud node could push with its [deploy keys](2026-12-26-cloud-nodes-take-work-once-an-agent-works.md) and then had to stop: a deploy key is no sign-in to GitHub's API, so `gh pr create` and Kaji's own `pull_request_create` failed there. Git had no author either, so the first commit failed until an agent made one up.

## Decision

- **The keys push, a token does the rest.** `cloud_pool.github_app` names a GitHub App of the user by its ID and private key. The daemon makes an installation token for each node and signs `gh` in there with it, over SSH.
- **A token opens the node's repositories only**, the ones that it has deploy keys for. Work for another repository brings a new token at once.
- **A node cannot merge** ([no longer so](../bug-fix/2026-12-29-cloud-nodes-push-and-merge-with-the-apps-permissions.md): the token has the permissions of the app, and pushes where a deploy key is refused). The token asks for `pull_requests: write` and `contents: read`, and for reading checks, actions and statuses where the app may. This holds even when the app itself may do more.
- **The app's key stays on the daemon's computer**, in a file that other users cannot read. The daemon refuses one that they can.
- **Renewed half an hour before its end**, by the check that each node gets every minute. The state is the token in memory: after a restart the daemon makes a new one, and the former ends by itself.
- **`gh` reads its file each time**, so sessions that are under way go on with the next token. An environment variable would keep the first one.
- **A sign-in of the user stays.** The node keeps a copy of what Kaji wrote. A `hosts.yml` that differs from it is not touched.
- **One token for each node, so one installation.** `gh` holds one account for github.com. Repositories of another owner than the first keep their deploy key, and `missing` names them.
- **Commits carry the author of the daemon's computer**, `user.name` and `user.email` of its global Git configuration, unless the setup script chose another.
- **All providers alike.** The steps go over SSH after the machine is up, so AWS and Google Cloud share them.
- **The record has one row for each node and repository** (`github_token`), not one for each hour.

## Alternatives considered

- **The daemon opens the pull request for the node**: no app to create, and nothing on the node. Only Kaji's own tools would work, `gh` in a script or a skill would not, and a node would need a way to call its daemon, which it has no credentials for today.
- **Copy the sign-in of `gh`**: works at once. An agent on any node could reach and merge in every repository of the account, also after the machine is gone.
- **A fine-grained personal token**: limited to repositories. GitHub has no way to create one for each node without its website.
- **Drop the deploy keys and push with the token**: one credential less. It would need `contents: write`, with which a node can merge, and pushes would stop an hour after the daemon goes away.

## Consequences

- The user creates and installs an app once. Without it nodes push as before.
- Pull requests are opened by the app's bot account, while commits are the user's.
- A daemon that is off for longer than half an hour can leave a node without a token until it is back. Pushing goes on.
- Agents on a node can read its token. It opens the repositories of that node for at most an hour, and is revoked when the node is destroyed.
- Connected computers that are no cloud nodes originally got no token, since their issuer may be asleep; they [now receive GitHub App tokens too](2026-12-30-every-host-gets-github-app-tokens.md) via `nodecreds`.

## Verification

- `github_app_test.go` in `packages/daemon/fleet/cloud` takes a node at AWS and one at Google Cloud through issue, a second repository, renewal and removal with stand-ins for both clouds. It also covers the request to GitHub with its signature and permissions, the reasons in `missing`, the sign-in of a user, and both scripts in a real shell.
- `gh` 2.108 read a file in the written form, with a made-up token.
- Not run: a node at a real cloud, and a pull request opened with a token of a real app.
