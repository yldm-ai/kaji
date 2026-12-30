# Agent Note: A host that joins gets EveryAPI by itself

Status: implemented

## Problem

On 2026-12-30 a Windows computer with WSL2 joined a fleet and was online, but every provider through EveryAPI said that the CLI was missing or not signed in, so placement gave it no work. The mechanism that brings both [existed](../feature/2026-12-27-every-node-gets-credentials-of-its-own.md), but only after `kaji host credentials enable`. Without that command the control computer passed over its hosts and said so nowhere except in `kaji host credentials`. A cloud node gets its token without such a command.

## Decision

- **No value for `node_credentials.enabled` means automatic**: each connected host gets the EveryAPI CLI, the agents and a token of its own, revocable and with an end, by the same rounds as before.
- **Automatic covers EveryAPI and GitHub App tokens.** Deploy keys and `node_credentials.tools` wait for `enable`, while [GitHub App tokens](../feature/2026-12-30-every-host-gets-github-app-tokens.md) inherit `cloud_pool.github_app` automatically unless `node_credentials.github: off` or `disable` is set.
- **The account is asked first.** While the control computer cannot list its tokens, a host gets no program and no token, and what it already has stays. `kaji host credentials` shows the reason.
- **Off stays off.** `disable` writes `false` instead of removing the value. A fleet that used the earlier `disable` is recognized by the reason in its record of revoked credentials.
- **The host proves that it works.** `NodePrepareRequest.Verify` has the host look at Claude Code through EveryAPI, after a token arrives and at each regular look. The result is in `kaji host credentials`. A host with an older daemon does not answer this and gets its token all the same.
- **Tests never use the account of whoever runs them**: under `go test` automatic is off unless the test brings accounts of its own.

## Alternatives considered

- **Keep the opt-in and show a hint when a host joins**: no money is spent without a command. The computer would still sit idle until somebody reads the hint, which is the reported problem.
- **Make all of `enable` the default**: one state less. Every computer that joins would get write access to the shared repositories without anybody having said so.
- **Issue the token in `kaji host add`**: the moment is obvious. Hosts also join through another computer, are offline at that moment or lose their token later, which the rounds cover.

## Consequences

- After the update, existing fleets whose control computer has an EveryAPI account issue tokens to their connected hosts and download about 1.5 GB to each that lacks the agents.
- Such a token has no spending limit unless `node_credentials.everyapi_quota_usd` sets one.
- The link still has to be private. A host on plain `ws://` in a local network gets nothing, and `kaji host credentials` says so.

## Verification

- `TestAHostThatJoinsGetsEveryAPIByItself`, `TestWhoTurnedItOffKeepsItOff` and `TestAnAgentThatCameToAUsersOwnSignInIsNoticed` in `packages/daemon/fleet/nodecreds`, and `TestAComputerThatJoinsIsReadyForEveryAPI` in `packages/daemon/server`, which runs two daemons without settings.
- Not run: the computer of the report and a token of the real gateway. Neither its control computer nor the host could be reached from where this was written.
