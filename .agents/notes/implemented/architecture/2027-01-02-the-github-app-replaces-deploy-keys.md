# Agent Note: The GitHub App replaces deploy keys

Status: implemented

## Problem

GitHub mails the owner of a repository for every deploy key that is added. Each cloud node added one for each of its repositories, and every repository that a prompt named was one of them, so starting a few nodes sent a burst of mails. 97 had come by 2027-01-02.

The user's GitHub App could do all of it, but [its token was the second choice](../bug-fix/2026-12-29-cloud-nodes-push-and-merge-with-the-apps-permissions.md): Git used it only where GitHub refused the key. So an app that works everywhere saved no key.

## Decision

- **With `cloud_pool.github_app`, no cloud node gets a deploy key.** `github: deploy_key`, the default, resolves to `app_token` then. Nobody has to change the configuration.
- **Git has a token for each owner** (`push_tokens.go`), for the opened repositories of that owner and with Contents and Workflows only. The token of `gh` is a separate one and goes on [following the work](../bug-fix/2026-12-29-cloud-node-github-app-tokens-follow-the-requested-owner.md). Without this, work that names a repository of another owner would stop the pushes of the session before, which the key hid.
- **Git asks a helper for exactly these addresses**, as for [private modules](../feature/2026-12-30-cloud-nodes-read-private-modules.md), and rewrites every SSH address of github.com to HTTPS. The reads are set up before the pushes, because they clear the sections of repositories that moved from one to the other.
- **The app decides what work may open.** A repository that a prompt names opens when the app is installed on it. Before, the `gh` account of the control computer had to administer it, and now that computer needs no `gh` sign-in.
- **Nodes that are up move over.** Git there uses the tokens at once. A key that the node has stays in `deployRepos`, unused, and is removed when the node is destroyed.
- **Connected hosts get no new key either while there is an app.** They keep those that they have: an older daemon there would go on using a key that is gone, and a host lasts, so its keys cause no mails.

## Alternatives considered

- **One key for all nodes, reused**: no mail after the first. Every node would hold the same key without an end, and GitHub takes a key for one repository only, so there would still be one for each.
- **Only remove keys more reliably**: keys already went with their node. The mail comes when one is added.
- **Turn the mails off or filter them**: GitHub has no switch for this kind alone, and a filter hides a key that somebody else adds.
- **The token of `gh` for Git too**: one token less for each node. It is for one owner at a time, see above.
- **Keep the key as a second way in**: it outlasts a control computer that is away. It is what sends the mails.
- **Remove the keys of nodes that are up**: no key would be left at once. It saves no mail, a push that is under way could lose its key, and a control computer that goes back to the build before would add all of them again. Nodes live for hours, and their keys go with them.
- **Remove the keys of hosts as well**: no key would be left. It needs hosts that report that they let go of a key, for no mail less.

## Consequences

- A control computer that is away for more than half an hour can leave nodes without a token that works. They push again once it is back.
- A repository without the app cannot be pushed to from a node, also where a key would have worked. `missing` of the node names it and the reason.
- Each node costs one more token an hour for each owner, and a look at its repositories every five minutes.
- Keys without a record, such as those of a control computer that was set up anew, are not found by this. They have to be removed by hand.

## Verification

- `push_tokens_test.go`: no key is added by several repositories, owners and hours; pushes for one owner outlast work for another; the reasons in `missing`; a node with a key moves over and keeps the key until it is destroyed; the scripts in a real shell with Git, over the settings of a node with keys.
- `TestWorkForACloudNodeOpensTheRepositoriesItNames` sends work in every way and counts no key. `TestHostGitHubAppDeployKeyReadReposAndOpenRepos` covers connected hosts.
