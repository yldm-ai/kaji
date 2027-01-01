# Agent Note: Local subscription account pool with quota rotation and EveryAPI overflow

Status: implemented

## Problem

[Several accounts of one agent](2026-12-26-several-accounts-of-one-agent.md) let a user add extra Claude Code and Codex accounts with separate local folders, but:

- Antigravity had no multi-account profile support, no per-account quota probing, no signed-out check, and no local OAuth token detection in `sandbox.SignIns`.
- On Linux and Windows, extra Claude Code accounts read no quota because `.credentials.json` was only read for the default account.
- Every session stayed pinned to the single account it started on. Users with multiple local Claude Code, Codex, or Antigravity subscriptions had to watch usage bars by hand, pick another account for new sessions, and manually switch when an account hit its limit or fall back to EveryAPI when all local subscriptions were depleted.

## Decision

`account_pool` (`DaemonConfig.AccountPool`, advertised via `ServerFeatures.AccountPool`) is enabled by default in `packages/daemon/config/config.go` and editable under Settings > Models & permissions.

- **Three local subscription pool families (`packages/protocol/account_pool.go`)**: `claude`, `codex`, and `antigravity` (`AccountPoolKinds`). A pool collects the base provider and every enabled local account profile extending that kind (`accountDir != ""`) whose credentials live locally on the host. Profiles with explicit API keys, custom commands, custom base URLs, or EveryAPI profiles never enter a local subscription pool.
- **Antigravity multi-account parity**: `packages/protocol/providers.go` defines `AntigravityAccountEnv = "ANTIGRAVITY_GEMINI_DIR"`. `providers.NewAccount("antigravity", ...)` creates `~/.antigravity-<slug>`, `addProviderAccount` auto-enables the `antigravity-provider` plugin so base `antigravity` stays registered, and `ACPProvider.launch` passes `--gemini-dir <dir>` with `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (without overriding `HOME`). `ACPProvider.signedOut` checks `agy login --status` (using a temporary shim `HOME` symlinking `.gemini` to the account directory when `ANTIGRAVITY_GEMINI_DIR` is set), and `packages/daemon/agents/usage` probes per-account Antigravity usage the same way. `packages/daemon/agents/usage/service.go` also reads `<CLAUDE_CONFIG_DIR>/.credentials.json` for non-default Claude Code accounts on Linux and Windows.
- **Quota-aware selection and rotation (`packages/daemon/agents/session/account_pool.go`)**:
  - `packages/daemon/server/usage_live.go` pushes observed usage windows into `session.Manager.NotifyAccountQuota`.
  - When a new session is created (`Manager.Create`) targeting a pool family and `account_pool` is enabled, `selectPoolAccount` scores every ready, non-signed-out, non-exhausted local account in that family by its maximum active window `UsedPercent` (lower used percent = more remaining quota), breaking ties by least-recently-used sequence (`lruSeq`) so equal-quota or unknown-quota accounts rotate cleanly. If all local accounts in the family are exhausted and the matching EveryAPI provider (`protocol.OverflowProvider(kind)`) is ready, the new session starts on EveryAPI.
  - Before starting a new turn on an existing session (`deliverPrompt`), `planProactivePoolSwitch` checks whether the session's current pool account is now exhausted or signed out, and proactively moves the session to the best available local sibling (or EveryAPI overflow) using the standard `applyProviderSwitchLocked` history-handover path.
- **Immediate mid-turn failover and EveryAPI overflow (`packages/daemon/agents/session/backup_model.go`, `turn_retry.go`)**:
  - In `planBackup`, when a pool account hits a usage/rate limit or billing depletion (`accountQuota(...).exhausted` of the account the turn began on), `poolBackupCandidates` runs ahead of explicit `backup_models` and cross-vendor `provider_fallback` (see [automatic provider fallback](2026-12-28-provider-rate-limit-fallback.md)). It marks the failing account exhausted until its reported reset time (or a default cooldown when no reset timestamp is available), orders the remaining local accounts in the same family by remaining quota and LRU, and appends the matching EveryAPI provider (`everyapi-claude`, `everyapi-codex`, `everyapi-antigravity`) once every local account is exhausted. A failed connection, an overloaded service or a missing sign-in leaves the turn to the rules without a pool, because it says nothing about the quota and the pool ends at a service that is billed by use.
  - In `passingFailure` (`turn_retry.go`), rate/usage limits skip same-account retry backoff when `hasPoolAlternative` reports another ready local account or EveryAPI overflow, so switching happens immediately rather than stalling behind retries.
  - Handover reuses `handOverLocked` (see [backup models](2026-12-26-a-backup-model-goes-on-with-a-turn.md)), keeping the same session, workspace, worktree, permission mode, and conversation history.
- **Local-only credentials**: Subscription OAuth tokens stay strictly on the local machine in each account's folder (`~/.claude*`, `~/.codex*`, `~/.antigravity*`, `~/.gemini/antigravity-cli`). `config.yaml` stores only the local folder path (`env`), never tokens, and `MsgProviderPoolStatusReq` / `MsgProviderPoolStatusResp` (`kaji provider pool`) exposes only status, quota percentages, reset times, and non-secret state. `packages/daemon/fleet/sandbox/signins.go` extends `SignIns` to detect Antigravity OAuth tokens so cloud nodes never carry local subscription credentials.

## Alternatives considered

- **Keep Antigravity as a single-account plugin and only pool Claude Code and Codex**: less code in `ACPProvider` and `usage`, but leaves Antigravity users without multi-account rotation or EveryAPI overflow parity. Adding `ANTIGRAVITY_GEMINI_DIR` and `--gemini-dir` with file-backed token storage keeps all three subscription families uniform.
- **Round-robin blindly without reading quota**: simpler state, since the session manager would not need usage observations, but it would keep routing new sessions onto an account at 95% usage while another account sits at 10%. Using observed `UsedPercent` with LRU tie-breaking prefers real headroom while still rotating evenly when usage has not been probed yet.
- **Store OAuth tokens in daemon secrets and inject them on launch**: would make syncing or rotating accounts across machines easier, but violates the rule that personal subscription credentials stay strictly local to the user's machine and never leave through config or RPC.
- **Rotate across different vendors before exhausting same-family accounts or EveryAPI**: reusing `provider_fallback` directly would jump from Claude account 1 to Codex instead of Claude account 2 or `everyapi-claude`, changing model behavior mid-task when the user specifically provisioned multiple accounts of the same provider. Placing `poolBackupCandidates` ahead of `backup_models` and `provider_fallback` preserves vendor continuity first.

## Consequences

- Users can configure multiple local Claude Code, Codex, and Antigravity subscription accounts (`kaji provider add <claude|codex|antigravity> <name>`), inspect pool status and quota ordering (`kaji provider pool [--refresh]`), rotate automatically by remaining quota, fail over across local accounts immediately on exhaustion, and overflow to EveryAPI when all local accounts are spent.
- Linux and Windows users now see quota readings for additional Claude Code accounts backed by `<CLAUDE_CONFIG_DIR>/.credentials.json`.
- `sandbox.SignIns` now rejects cloud nodes that contain Antigravity OAuth token files, matching existing Claude Code and Codex guards.
- Because `account_pool` is enabled by default, starting a session on one account of a multi-account family may place it on a sibling account of the same family with more remaining quota; users who want strict pinning can turn off `account_pool` in Settings > Models & permissions (older clients saving `DaemonConfig` without `accountPool` preserve the daemon's current value).
- Cooldown state for exhausted accounts is kept in memory on the daemon (resetting on restart or when a fresh usage probe shows the window has recovered), and an account without a parsed reset timestamp uses a default cooldown before re-entering rotation.

## Verification

- `packages/protocol/account_pool_test.go`: `TestAccountPoolKindsAndEnv` verifies pool families, `AntigravityAccountEnv`, and `OverflowProvider`.
- `packages/daemon/fleet/sandbox/signins_test.go`: `TestSignIns` verifies detection of default, profile, unified-session, and env-var Antigravity OAuth token files alongside Claude and Codex.
- `packages/daemon/agents/providers/accounts_test.go`: `TestNewAccountNames`, `TestAccountsKeepTheirConversationsApart`, and `TestAntigravityDerivedAccountLaunchAndSignedOut` verify derived Antigravity profiles, `--gemini-dir` launch args, `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1`, and signed-out detection/snapshot errors.
- `packages/daemon/agents/usage/accounts_test.go`: `TestQuotaOfEachAccount`, `TestQuotaOfEachAntigravityAccount`, and `TestQuotaOfEachClaudeAccountFileCredentials` verify per-account quota reads across Codex, Antigravity, and file-credential Claude accounts.
- `packages/daemon/agents/session/account_pool_test.go`: `TestAccountPoolSelectsHighestRemainingQuotaAndRotatesLRU`, `TestAccountPoolMidTurnExhaustionSwitchesAccountThenEveryAPI`, `TestAccountPoolProactiveSwitchOnNextTurnAndRecovery`, `TestAccountPoolAllExhaustedOnCreateOverflowsToEveryAPI`, `TestAccountPoolKeepsAnAccountThatIsNotUsedUp`, and `TestAccountPoolStatusExcludesNonPoolProfiles`.
- `packages/daemon/server/account_pool_rpc_test.go`: `TestProviderAccountPoolRPCAndLocalCredentials` verifies RPC `provider.account.add`, `provider.pool.status`, plugin auto-enabling, config persistence, and credential locality.
- `apps/cli/internal/toolcmd/provider_pool_test.go` and `apps/internal/state/agent_sign_in_test.go`: verify `kaji provider pool` output and Antigravity sign-in commands/parsing.
