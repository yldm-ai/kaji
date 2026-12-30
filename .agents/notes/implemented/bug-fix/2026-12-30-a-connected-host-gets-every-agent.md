# Agent Note: A connected host gets every agent

Status: implemented

## Problem

On a connected host, `everyapi-codex`, `everyapi-antigravity`, `everyapi-pi` and `everyapi-opencode` were unavailable with "CLI not found on PATH", so placement found no provider there. [Credentials for every node](../feature/2026-12-27-every-node-gets-credentials-of-its-own.md) installed the `everyapi` CLI and Claude Code only, while the images of cloud nodes also have Codex, Antigravity and Pi. A host whose user had signed in to EveryAPI got no program at all, as if the sign-in brought the agents along.

The folders were not the cause: [the daemon completes its PATH](2026-12-26-the-daemon-completes-its-path.md) with those that the installers use. The programs were not there.

## Decision

- **`node_credentials.install_agents` covers all programs that `everyapi use` starts for Kaji's providers** (`moreAgents` in `packages/daemon/fleet/nodecreds/node.go`): `pi`, `codex`, `agy` and `opencode` beside `everyapi` and `claude`.
- **The four come in the background**, one after the other. The credentials wait for `everyapi` and `claude` only. Afterwards the providers are looked at again, so placement sees them without a restart.
- **A program that is on the PATH is never replaced or updated.**
- **A host with a sign-in of its user's gets them too.** Its sign-in stays as it is.
- **What failed is tried again after an hour**, and `kaji host credentials` says why until it works. An installation ends with the daemon, and the next daemon starts it anew.
- **The publishers' installers for one user are used, without `sudo` or questions.** Pi is the exception: its installer needs Node.js and npm, so the build with its own runtime is taken and checked against the release's `SHA256SUMS`, as in cloud images.

## Alternatives considered

- **Install a program when a session asks for its provider**: nothing is downloaded that nobody uses. Placement only chooses hosts whose provider is ready, so no session would ever ask.
- **Install all before the credentials are handed out**: one path and no state. It holds up the credentials, and work that waits for access to a repository, by the download of a gigabyte.
- **More folders on the daemon's PATH**: no download. It finds nothing on a host where the programs were never installed.

## Consequences

- A host that joins downloads about 1.3 GB more, and so does each host of an existing fleet once it runs this version. This includes laptops. `node_credentials.install_agents: false` on the control computer turns it off for all hosts, also for `everyapi` and `claude`.
- The host needs this version itself: the list is in its daemon, not in that of the issuer. One that cannot update stays as it is.
- A fleet without `kaji host credentials enable` gets them too, [while its control computer has an EveryAPI account](2026-12-30-a-host-that-joins-gets-everyapi-by-itself.md).
- The installer of Antigravity adds a line for `~/.local/bin` to the shell profiles. It has no option against that.
- On Windows without bash the installers fail and are listed as missing, as those of `everyapi` and `claude` were before.

## Verification

- `TestEveryAgentComesToAHost`, `TestClosingANodeEndsItsInstallers` and `TestNoAgentsAreInstalledWhenThatIsOff` cover a user's own sign-in, a second question during an installation, a failure, the end of the daemon and the setting.
- By hand on 2026-12-30 on Ubuntu for amd64, the four commands ran with an empty home folder, a short PATH and no terminal. Each took 4 to 14 seconds, and its program was found and started.
- Not run: the host with the problem, which could not be reached, macOS, arm64 and Windows.
