# Agent Note: The daemon signs in to GitHub and chooses where imported projects live

Status: implemented

## Problem

A project was a folder that had to exist on the host first. Cloning one asked for a folder and needed git or `gh` to be signed in on that host already, which a phone user or the owner of a fresh server has no convenient way to do. Placement only uses hosts that have the project, so each further host needed the same preparation by hand.

## Decision

`project.import.request` takes a repository and makes it a project in a folder that the daemon chooses. The daemon has a GitHub sign-in of its own for listing repositories and for cloning those the host cannot reach otherwise.

### Sign-in

- **OAuth device flow** in `packages/daemon/repo/githubauth`: the daemon shows a code, and the user enters it on any device. The daemon needs no open port, no callback address and no client secret.
- **The client ID comes from the build or from the user.** `githubauth.DefaultClientID` in the source is the OAuth app of Kaji on github.com. A GitHub at another address has none, so the dialog and `kaji project github login --client-id` ask for one, and the daemon keeps it as `projects.github_client_id` in its configuration.
- **The scope is `repo`**, the smallest OAuth scope that reads private repositories. It grants writing as well.

### Where the token goes

- It lies in the daemon's sealed secrets as an internal entry, which the secret list does not show and no session environment contains. No protocol message has a field for it.
- **The host's own access goes first.** The token is used only after git or `gh` was refused, and only for GitHub's https address. What the user set up keeps deciding which account acts.
- git receives it through a credential helper in the environment of that one process. It is in no command line, remote address or credential store. Configured helpers are dropped for the call because they would store it, hooks are off, and only the web transport is allowed.
- **Repository code does not run beside it.** A pull fetches with the token and then integrates without it. A repository with a pre-push hook is not pushed with it: the hook would receive the token, and skipping the hook would skip the user's check. The error says so.
- This keeps the token away from agents that use what Kaji offers them. It is no boundary against a program with the rights of the user who runs the daemon, which can read the daemon's files.

### Folders

- The folder is `<root>/<host>/<owner>/<repo>`, with `-2`, `-3` and so on when something else has the name. The root is `projects.root`, or `projects` in the Kaji home.
- A repository that is a project already is returned instead of cloned, wherever it lies. A checkout whose project was deleted is registered again. Deleting a project keeps its files.

### Organizations and several repositories

- **`github.repo.list` takes an `owner` and tells the `owners`** that have a repository in reach, with their number. Both come from the whole list that the daemon has already. The import of an organization in Team built its choice from the 50 repositories pushed to last, so others did not show. GitHub's own list of organizations needs the scope `read:org`, and would also name those without a repository to import.
- **The client imports one repository after the other** with `project.import.request`. One that fails does not keep the others from it.
- **`kaji project import --org` takes names or `--all`.** Taking a whole organization needs a word of its own, since it can clone hundreds of repositories.

### Other hosts

`project.sync.request` asks a connected host to import the repository of a project. Only the address travels: the host clones with its own access or its own sign-in. Placement asks for the same import when it chooses a host without the project, see [placement clones missing projects](2026-12-26-placement-clones-missing-projects.md).

## Alternatives considered

- **`gh auth login` on the host as the only sign-in**: it is mature and also serves the user's terminal. It has to be installed on every host, and its sign-in is available to each session there. It stays the first choice where it exists.
- **The client ID of `gh`**: sign-in would work in every build without setup. Users would approve an app called GitHub CLI for something else, and GitHub can withdraw such a use at any time.
- **A web flow with a callback**: one click less. It needs a client secret in a public binary and an address of the daemon that the user's browser reaches.
- **A GitHub App with chosen repositories**: narrower access than `repo`. The user has to install it for each account or organization before anything shows up. Tokens that expire are renewed, so the client ID of such an app works too.
- **Sending the token to the other host in a sync**: private repositories would arrive everywhere at once. Each host would then hold an access that its owner never approved, and signing out would have to reach all of them.
- **Cloning on other hosts automatically during placement**: no manual step. A session would start only after a clone of unknown length, on a host the user did not choose for that code. [A later decision](2026-12-26-placement-clones-missing-projects.md) weighs this differently and does it.

- **One request that imports a whole organization**: less traffic. It would need progress, an end in the middle and a resume, which one clone after the other has by itself.
- **All clones at the same time**: faster for small repositories. Several large ones would share the network and the disk of the host with running sessions.

## Consequences

- A host without git credentials can import, fetch, pull and push private GitHub repositories.
- **Every build signs in as the OAuth app `kaji` of the organization `yldm-ai`.** Its owners can end that sign-in for everybody.
- Pull request and issue functions still need `gh` on the host.
- A sync brings only what was pushed.
- Git LFS files are not fetched with the token when a pull is integrated.
- Signing out deletes the token but does not revoke the app on GitHub. The status names the page where the user does that.
- An organization that restricts third-party apps shows no repository until an owner approves the OAuth app. The list cannot say so, because GitHub does not.
- Up to 5000 repositories are listed, and the list is up to one minute old.

## Verification

- `packages/daemon/repo/githubauth/githubtest` is a fake GitHub with the device flow, the repository list and private repositories over git's own HTTP backend. The tests of the daemon, the CLI and the app use it.
- `packages/daemon/server/projectimport_test.go` imports, fetches, pulls and pushes a private repository, looks for the token in all files outside the secret store, and places a session on a second daemon after a sync.
- `apps/internal/ui/modals/add_project_github_test.go` goes from sign-in to import on a desktop and a phone.
- `TestTeamImportsRepositoriesOfAnOrganization` finds an organization behind 60 other repositories on a desktop and a phone, and imports two of its repositories. `TestCLIImportsAndSyncsAProject` imports a whole organization of which one repository is empty.
- No test and no manual run has used github.com. The first release with a client ID has to confirm the sign-in.
