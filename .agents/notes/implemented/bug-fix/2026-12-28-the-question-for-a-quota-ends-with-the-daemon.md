# Agent Note: The question for a quota ends with the daemon

Status: implemented

## Problem

Where Kaji has no Codex sign-in that works, it starts a short-lived `codex app-server` to ask for the quota. `Registry.Close` waited only for catalog probes, so a daemon that stopped returned from `Close` while that Codex still ran and wrote to its folder. On a build machine with Codex installed the scenario `TestKajiAddSSHHostInPlace` failed for this reason: the home folder of the test could not be removed because `.codex` was filled again.

## Decision

`Registry.CodexUsage` (`packages/daemon/agents/providers/registry_ext.go`) counts its running questions and binds them to the registry. `Close` cancels them and waits for them together with the catalog probes, for at most five seconds. `Retire`, which runs after a change of the settings, leaves them alone: the answer is still wanted, and a canceled question would show the account as not readable.

## Alternatives considered

- **Keep the real Codex out of that scenario**: hides that the daemon leaves a process behind.
- **Cancel with the context of the catalog probes**: `Retire` cancels it too.

## Consequences

- A daemon that is asked to stop while Codex answers slowly can take up to five seconds longer.

## Verification

- `TestCloseEndsTheQuestionForAQuota` in `packages/daemon/agents/providers/catalog_test.go`.
