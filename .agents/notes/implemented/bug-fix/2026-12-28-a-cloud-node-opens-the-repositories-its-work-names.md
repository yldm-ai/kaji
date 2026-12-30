# Agent Note: A cloud node opens the repositories that its work names

Status: implemented

## Problem

Sessions on cloud nodes could not clone a private repository, and `gh auth status` said that nobody was signed in. The accounts were fine: the nodes had [deploy keys](../feature/2026-12-26-cloud-nodes-take-work-once-an-agent-works.md) for the project of their workspace, and the [GitHub App](../feature/2026-12-27-cloud-nodes-open-pull-requests.md) was installed on all repositories. Nobody had asked for the other repository.

- A node got access when it was created and when placement chose it, for the project of the workspace only. A task such as "fix the modal (repo owner/web)" in a workspace of another project gave none.
- Work for a node that the caller named did not pass placement, so it gave no access at all.
- A node that was created without a repository had none, and a node with none gets no token for `gh` either. Nothing in `missing` said so.
- Agents then tried `gh auth login`, whose code ran out with nobody there. A sign-in that ended also stayed in the way: Kaji never replaces a sign-in of the user, and did not look whether it still worked.

## Decision

- **The work decides.** Before a request with work goes to a cloud node, the daemon that owns the node reads the repositories out of its prompt and gives the node a deploy key and a new token for them. That daemon is the only way to the node, so it sees the work of placement, of sessions, of other computers and of apps.
- **Only what is known.** An owner counts when the daemon has a project of theirs or `cloud_pool.projects` names one, or when the GitHub App [is installed](2026-12-29-cloud-node-github-app-tokens-follow-the-requested-owner.md) on their account, and the GitHub account of its computer has to administer the repository. Other text with a slash in it is ignored without a word.
- **Only from those who may start work here.** They can have an agent use this computer's GitHub account anyway. A device that may only read gives a node nothing. A routed session is judged by the rights in its hello.
- **The text of an issue does not count.** Work can start from an issue, whose text becomes the prompt, and anybody may write one.
- **A node cannot ask.** It has no request for more access, so an agent there stays with the repositories that its work named.
- **The work waits up to 15 seconds.** The first command on the node then finds the access. Giving it goes on after that, but a routed session answers no ping meanwhile and must not look dead.
- **A sign-in on the node stays while it works.** When `gh` says that nobody is signed in, or GitHub answers 401, Kaji keeps a copy as `~/.config/kaji-node/gh-ended` and signs the node in. No answer from GitHub changes nothing.
- Renewal, scope and revocation are those of the two notes above.
- **A token is renewed while the node does not answer, too.** Renewal hung on the answer of the node's daemon, so long work that kept it busy could lose its token. It goes over SSH and does not need that daemon.

## Alternatives considered

- **Let the node ask for what Git wants to open**: it covers repositories that no text names. An agent that follows a planted instruction could then open every repository of the account.
- **A list of allowed repositories in `config.yaml`**: explicit. Work would go on failing until somebody adds the repository, and a pattern such as `owner/*` gives every node all of them.
- **A token for the whole installation**: one request. It is the main key that nodes are not to have.

## Consequences

- Naming a repository in a prompt gives write access to it on that node, also when the text only mentions it. It lasts until the node is destroyed.
- A repository that work needs but does not name, such as a private dependency, still belongs in `cloud_pool.projects`.
- The control computer has to run this version. The nodes and the other computers may be older, but work that another computer hands to placement opens repositories only when that computer has it too.

## Verification

- `named_repos_test.go` in `packages/daemon/fleet/cloud` covers what counts as a repository, and a node without one from its first work through renewal to its removal. `TestGitHubSignInScript` runs the script in a real shell with a `gh` that answers in each way.
- `TestWorkForACloudNodeOpensTheRepositoriesItNames` in `packages/daemon/server` sends work from a session, through a passed-on request, through a routed session and through placement, and checks an issue and a device that may only read.
- `TestLongWorkKeepsItsToken` runs work for three hours, two of them without an answer of the node's daemon. It fails without the change.
- `gh` 2.106 was asked while signed out (exit code 4) and with a made-up token (HTTP 401).
- Not run: a node at a real cloud.
