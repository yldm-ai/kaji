# Agent Note: Every host gets GitHub App tokens when it joins

Status: implemented

## Problem

Connected host `pve9` joined a fleet without `gh` signed in, causing a session to stall for 59 minutes unable to open PR 1958 until a person opened the pull request manually. Previously, `packages/daemon/fleet/nodecreds` only issued deploy keys after `kaji host credentials enable` and never issued GitHub App tokens, while cloud nodes received GitHub App tokens automatically from `cloud_pool.github_app`.

## Decision

- **Connected hosts receive GitHub App installation tokens over the `nodecreds` RPC.** `Manager` on the control computer issues short-lived installation tokens via `cloud.GitHubApp` and delivers them through `NodePrepareRequest` / `NodeInstallRequest` over the existing private transport check (`ssh://`, `wss://`, Tailscale, or loopback). No manual `gh auth login` is needed on the host.
- **Automatic mode inherits `cloud_pool.github_app` and `cloud_pool.read_repos`.** When `node_credentials.enabled` is unset (automatic mode) and `node_credentials.github` is not `"off"`, connected hosts inherit `cloud_pool.github_app` and `cloud_pool.read_repos` unless `node_credentials.github_app` or `node_credentials.read_repos` overrides them. GitHub App provisioning runs even when the control computer has no EveryAPI account. `node_credentials.github: off` turns off GitHub provisioning on connected hosts, and `kaji host credentials disable` turns off all node credentials.
- **The host configures `gh`, `git` push, private read tokens, and git identity.** On install, `Node` writes `hosts.yml` (mode `0600`) and `config.yml` inside the host's `gh` config directory, installs `gh` into `~/.local/bin/gh` when missing and agent installation is enabled, masks token values in session logs, sets global `user.name` and `user.email` from the control computer if unset, and updates Kaji's included `gitconfig` with a `git-credential` helper and SSH-to-HTTPS `url.insteadOf` rewrites for repositories the app can write to. Deploy keys keep precedence over token push when both are present, and `read_repos` receive read-only per-owner credential helpers.
- **Tokens renew half an hour before expiry and are revoked immediately when access ends.** Tokens are held in memory on the control computer, renewed 30 minutes before their 1-hour expiry, and re-checked every 5 minutes for permission changes. Each node and repository keeps one `github_token` row in the `node_credentials` ledger whose `expires_at` updates in place. Removing the host, setting `github: off`, or disabling `node_credentials` revokes active tokens at GitHub immediately, and disabling clears Kaji's `hosts.yml` and `gitconfig` include.
- **Working user sign-ins stay; expired ones are moved aside.** `Node` records the SHA-256 hash of Kaji's `hosts.yml` in `state.json`. If `hosts.yml` differs, `Node` checks `gh api --hostname github.com rate_limit`: a working sign-in stays untouched, whereas an HTTP 401 or exit-4 sign-in is backed up to `<dir>/gh-ended` and replaced. Control computer handover keeps the recorded hash so the new issuer recognizes and replaces the file.
- **Work placement and named repositories target the right installation.** `forwardWorkspace` calls `nodecreds.Prepare` for non-cloud hosts and `openNamedRepos` calls `nodecreds.OpenRepos` so the token switches to the installation covering the active repository. When a host has no known repositories yet, `cloud.GitHubApp.FindAccess` selects the app's best active installation.

## Alternatives considered

- **Require `kaji host credentials enable` or a separate `node_credentials.github_app` block**: keeps connected hosts opt-in. Fleets that already configured `cloud_pool.github_app` would still leave newly joined hosts without `gh` auth until someone edits `config.yaml` again, repeating the failure on `pve9`.
- **Run the cloud node SSH scripts against connected hosts**: reuses `fleet/cloud` shell scripts directly. Connected hosts can join over `wss://` or Tailscale without SSH access from the control computer, and the `nodecreds` RPC already handles crash-safe file ownership (`state.json`), secret masking, and clean removal.
- **Proxy pull request creation through the control computer**: keeps GitHub tokens off connected hosts. Direct `gh` commands, `git push`, and scripts running in host sessions would still fail without a signed-in `gh`.

## Consequences

- Joining hosts automatically get `gh` authentication, HTTPS `git push` access, private module read tokens (`read_repos`), and git commit identity within seconds on any private link, without manual login.
- Access is bounded by the GitHub App's installed repositories and permissions, expires within an hour if the control computer goes away, and is revoked immediately when a host is removed or disabled.
- A control computer that sleeps or goes offline for longer than 30 minutes can leave connected hosts with an expired token until it returns.
- Existing fleets with `cloud_pool.github_app` configured start provisioning connected hosts after upgrading unless `node_credentials.github: off` or `kaji host credentials disable` is set.
- Hosts running an older daemon that does not report `SupportsGitHubToken` do not receive tokens and surface an upgrade message in `kaji host credentials`.

## Verification

- `packages/protocol`: `TestNodeCredentialsConfig` validates `github_app`, `read_repos`, and `github: off`.
- `packages/daemon/fleet/cloud`: `TestGitHubAppToken` covers `FindAccess` with an empty repository list and `IssueToken` returning the installation's repositories.
- `packages/daemon/fleet/nodecreds`: `TestAHostThatJoinsGetsGitHubAppByItself`, `TestHostGitHubAppPreservesWorkingUserSignInAndReplacesExpired`, `TestHostGitHubAppDeployKeyReadReposAndOpenRepos`, and `TestHostGitHubAppOlderDaemonAndControlHandover` verify automatic provisioning (including without EveryAPI), real `git credential fill`, `git ls-remote --get-url`, and real `gh auth token`, renewal without duplicate ledger rows, working vs expired user `hosts.yml`, deploy key precedence, `read_repos`, `Prepare` / `OpenRepos` installation switching, revocation on removal / disable / `github: off`, older daemons, and control handover.
- `packages/daemon/server`: `TestAComputerThatJoinsInheritsCloudGitHubApp` runs two live daemons where the issuer only configures `cloud_pool.github_app` and verifies automatic `hosts.yml` provisioning, real `git credential fill` and `gh auth token`, `GitHubReady`, and token revocation on `RemoveHubHost`.
- Not run: live rollout and `gh auth status` / test PR verification on `pve9`. This environment is an isolated cloud worker with no network route or control access to `pve9` or its control computer.
