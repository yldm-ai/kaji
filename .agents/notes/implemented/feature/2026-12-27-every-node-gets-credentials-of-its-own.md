# Agent Note: Every node gets credentials of its own when it joins

Status: implemented

## Problem

A cloud node came with an EveryAPI token and deploy keys, while a computer added with `kaji host add` came with nothing: someone had to sign in to EveryAPI there, approve it on a phone, and sign in to GitHub with an account that reaches every repository. Nothing ended those sign-ins when the computer was removed, and nowhere was written down which computer had what.

## Decision

- **One daemon issues for the fleet.** `kaji host credentials enable` is the one approval, on the computer that is signed in to EveryAPI and `gh`. EveryAPI alone [needs no approval](../bug-fix/2026-12-30-a-host-that-joins-gets-everyapi-by-itself.md). `packages/daemon/fleet/nodecreds` holds both halves: `Manager` on the issuer, `Node` on every daemon. A node takes credentials from one issuer. That is the [control computer](../architecture/2026-12-27-one-control-computer.md), and a node lets a new one take the place of the former.
- **State decides, not events.** Each minute, and after a change of the hosts, the manager compares hosts, settings and record, then issues what is missing and revokes what has no owner. A restart, a failed call or a removal on another computer therefore needs no case of its own. A node that refused is asked again after ten minutes, but one that could not be reached said nothing, so the next round a minute later tries it again, and a link that is down is not taken for a daemon too old for credentials.
- **The record comes first.** A row in `node_credentials` is saved before the credential exists and kept after it ends, without its value. When creating fails and cannot be undone, the row stays until revoking works.
- **EveryAPI:** a token per node for 30 days, [without a limit unless one is set](2026-12-29-node-tokens-have-no-limit-of-their-own.md). It lasts 37 days, so sessions that started with it can end after the next one arrived. It has no address limit, unlike that of a cloud node, since the address of a home computer changes.
- **A node cannot get around its quota.** One that lost its token gets the same one back, with what that has left, and none once it is [used up](../bug-fix/2026-12-28-a-used-up-quota-is-not-an-expired-sign-in.md). Only when the account no longer has the token does the node get another, at most three in 30 days.
- **GitHub:** a deploy key per node and repository. Repositories are those in `node_credentials.repos`, projects that both the node and the issuer have, and the one that work or `kaji project sync` brings there. A node naming a repository is not enough. GitHub ends no deploy key by itself, so the manager revokes those of a node that was away for 37 days.
- **Other tools** are pairs of commands in `node_credentials.tools`, one that prints a credential and one that revokes it. They also serve cloud nodes.
- **What the user set up stays.** A node where somebody signed in to EveryAPI, to GitHub with `gh` or in Kaji, or set `core.sshCommand`, gets nothing of that kind. Git settings are in a file of Kaji's, which `~/.gitconfig` only includes, and the SSH wrapper changes nothing for other addresses.
- **The programs come too**: all agents that EveryAPI starts for Kaji, also where the user signed in, see [a connected host gets every agent](../bug-fix/2026-12-30-a-connected-host-gets-every-agent.md).
- **Secrets travel only where nobody can read them:** SSH, `wss://`, AnyTLS, Tailscale or the loopback interface.
- **Cloud nodes** keep their own steps, since they need access before a daemon runs there. They write to the same record, and what `destroy --forget` leaves behind is revoked from there.
- **A session cannot turn it on.** The command refuses with `KAJI_SESSION_ID` set, and the setting is in `config.yaml` only. As for the cloud pool, this guards against eagerness and is no security boundary.

## Alternatives considered

- **Installation tokens of a GitHub App**: they end after an hour, cover several repositories and work with `gh pr create`. They need an app registered by every user, its private key on the issuer and a refresh each hour while the issuer may be asleep. Cloud nodes [get them for pull requests](2026-12-27-cloud-nodes-open-pull-requests.md), since their daemon is awake while it manages them; other computers originally did not, and [now get them as well](2026-12-30-every-host-gets-github-app-tokens.md) when an app is configured.
- **A fine-grained personal token per node**: limited to repositories as well. GitHub has no way to create one without its website.
- **Copy the issuer's sign-ins to each node**: nothing to create. One stolen computer opens both accounts, and removing it ends nothing.
- **Hand the token out for each session instead of keeping it on the node**: less lies on the disk. Sessions of a node would stop whenever the issuer is off, and an agent can read its own environment anyway.
- **Issue on the daemon where the host was added**: no issuer to choose. Every computer would need the accounts, which is what this avoids.
- **Store the tokens on the issuer to give a lost one back**: the issuer would hold the secrets of all nodes. The account shows the key of a token, so it is read there when needed.

## Consequences

- A joined computer has its credentials within seconds, and a few minutes later when agents have to be installed first.
- Sessions on a node run as the user of its daemon and can read its credentials. The repository list, the revocation and a quota, where one is set, bound the damage; the token is hidden in what sessions print.
- Whoever is in the fleet gets a token. A daemon that adds a host spends the quota of the issuer.
- The issuer has to run for a revocation. Until then a token ends by its expiry, while deploy keys go on.
- With the quota lowered, the earlier token still lasts until its expiry.
- A computer that is removed while it is off keeps files that no longer work, until it hears of its removal.
- A tool that is taken out of the configuration before its credentials ended leaves them listed, because only its command can revoke them.

## Verification

- `packages/daemon/fleet/nodecreds/nodecreds_test.go` covers issue, renewal, expiry, removal, failures of each side, the limit on repeats, the user's own sign-ins, and git itself with an `ssh` that reports its key.
- `TestJoiningTheFleetBringsCredentialsAndLeavingEndsThem` in `packages/daemon/server` runs three daemons, where the computer joins and leaves through one that does not issue.
- By hand on 2026-12-27, with two daemons of the built CLI on one Linux computer and an empty home folder for the node: a real deploy key for `yldm-ai/kaji` was issued, the node cloned and pushed a branch with it, and the key was gone 2 to 4 seconds after `kaji host rm` and after turning it off. The real `everyapi` CLI issued and revoked tokens at a local stand-in for the gateway, and a turn of `everyapi-claude` ran with one.
- Not run: a token of the real gateway, a node at a real cloud, and macOS.
