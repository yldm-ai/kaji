# Agent Note: Automatic provider fallback on rate limits and connection errors

Status: implemented

## Problem

[Backup models](2026-12-26-a-backup-model-goes-on-with-a-turn.md) let a failed turn continue on another model, but `backup_models` is empty by default. When a session hits a rate limit (429) or cannot connect to the model after retries, it still stops with an error unless the user manually configured a backup list ahead of time. Furthermore, some connection failures such as `"cannot connect to model"`, `"could not reach the model"`, `RESOURCE_EXHAUSTED`, and `ECONNREFUSED` were not covered, and the UI only showed an inline timeline handover row rather than a persistent session-level fallback indicator with a quick switch-back action.

## Decision

`provider_fallback` (`DaemonConfig.ProviderFallback`, advertised via `ServerFeatures.ProviderFallback`) is enabled by default in `packages/daemon/config/config.go` and editable under Settings > Models & permissions.

- **Built-in cyclic provider rotation (`packages/protocol/backup_model.go`)**: when `provider_fallback` is enabled and no explicit `backup_models` entry takes over first, `planBackup` in `packages/daemon/session/backup_model.go` rotates cyclically across `codex -> claude -> antigravity` (and keeps EveryAPI providers on their own `everyapi-codex -> everyapi-claude -> everyapi-antigravity` ring). Custom profiles that extend a ring member rotate to the remaining ring members. Providers outside both rings do not enter automatic rotation.
- **Trigger boundary**: explicit `backup_models` still runs on all `modelFailed` errors (including `IsRefusedError`). Automatic provider rotation triggers only on `isRateLimitOrConnectionError`: HTTP 429 / usage and rate limits, billing depletion, transient connection and service failures (`IsPassingError`), and refused connections (`IsConnectionRefusedError`). Authentication and unknown-model errors (`401`–`404`, `IsRefusedError`) do not auto-rotate so sign-in and model-selection errors remain visible.
- **A refused provider that took over is passed over**: a provider can be installed and read as ready without being signed in. Once a hand-over is under way, a refusal of the provider that took over moves on to the next one of the ring. When nobody is left after a refusal, `goBackLocked` returns the session to its own model, thinking option and original error, so it does not stay on a provider the user never chose. The failed row names the provider that needs a sign-in. After a rate limit or a lost connection of the last provider the session stays there, unless its own model has a reset to wait for.
- **Expanded error matching (`packages/daemon/providers/passing_error.go`)**: `matchesPassingErrorText` matches `"cannot/can't/could not/unable to/failed to connect|reach"`, `"could not be reached"`, `resource[_ ]?exhausted`, and `too_many_requests`. `IsPassingError` continues to return `false` for `ECONNREFUSED` (see [turn retries](2026-12-26-a-turn-is-tried-again-after-a-passing-failure.md)) so the daemon never wastes retries on the same unreachable endpoint, while `IsConnectionRefusedError` lets `planBackup` switch immediately to the next provider.
- **Same session, worktree, permission mode, and context**: fallback uses the existing `handOverLocked` and `applyProviderSwitchLocked` path, preserving session ID, workspace, worktree (`Cwd`), conversation history handoff, goal, rules, and queued messages. Tried providers are tracked per work item (`providerTried`) so rotation never loops back to a provider that already failed. `keepsMode` resolves `plan` and `full-access` through `protocol.ResolveSessionMode` in addition to `default`, allowing ACP providers such as Antigravity (`code`, `read-only`, `yolo`) to take over without escalating permissions.
- **Session-level UI indicator via labels**: cross-provider handovers record `kaji.provider_fallback_from`, `kaji.provider_fallback_from_model`, and `kaji.provider_fallback_error` in `SessionSnapshot.Labels`. Both desktop (`providerFallbackCallout`) and mobile (`phoneThread.providerFallback`) render a warning banner showing the source and target providers, the triggering error, a "Switch back" action, and a dismiss button alongside the inline `model_backup` timeline row. Returning to the original provider (`goBackLocked`), manually changing provider/model (`Manager.Update`), or dismissing clears these labels.

## Alternatives considered

- **Leave `backup_models` manual-only**: gives users full control over which providers ever receive conversation history, but leaves sessions stuck on 429 or outage errors out of the box unless every user configures a list first. Making `provider_fallback` an on-by-default toggle in Settings > Models & permissions gives automatic continuity while remaining one switch away from opting out.
- **Add new struct fields to `SessionSnapshot` for fallback state**: cleaner Go typing, but `SessionSnapshot` has field-count-checked fast codecs and equality guards across daemon store and client packages. Storing fallback state in `SessionSnapshot.Labels` (matching `LabelMovedTo` and `LabelShip`) avoids codec churn, persists automatically in SQLite, and clears cleanly through `UpdateSessionRequest.Labels`.
- **Mix EveryAPI and bare CLI providers in one rotation ring**: would provide more hops when both are installed, but cloud hosts authenticated only via EveryAPI would fail against unauthenticated bare CLIs (and vice versa). Keeping separate native and EveryAPI rings avoids dead hops and unexpected credential boundaries.
- **Make `IsPassingError` match `ECONNREFUSED`**: simpler than adding `IsConnectionRefusedError`, but would cause the daemon to wait through multiple retry delays against a dead local proxy or refused socket before failing over.

## Consequences

- Sessions on Codex, Claude Code, or Antigravity automatically recover from rate limits (429) and connection failures after retries without losing worktree or conversation context, and users can see the fallback banner and switch back in one click.
- Older clients that save `DaemonConfig` without `providerFallback` preserve the daemon's existing setting in `MsgDaemonConfigSetReq`.
- Because `provider_fallback` is on by default, a session whose active provider hits 429 or loses connectivity will hand its conversation history to the next ready provider in the ring unless the user turns the setting off.
- Providers outside the two rotation rings (such as `opencode` or custom standalone providers) still rely on explicit `backup_models`.

## Verification

- `packages/protocol/backup_model_test.go`: `TestProviderFallbackRotation` verifies cyclic native, EveryAPI, and custom-profile rotations.
- `packages/daemon/providers/passing_error_test.go` and `perf_parity_pass6_test.go`: verify expanded connection/429 wording, `IsConnectionRefusedError`, and zero-alloc regex parity.
- `packages/daemon/session/backup_model_test.go`: `TestProviderFallbackRotationCodexClaudeAntigravity`, `TestProviderFallbackCyclicWrapAndSkipUnavailable`, `TestProviderFallbackAllFailNoLoop`, `TestProviderFallbackPassesOverASignedOutProvider`, `TestProviderFallbackEveryAPIRotation`, `TestProviderFallbackDisabledAndErrorBoundaries`, and `TestProviderFallbackKeepsACPModeAliases`.
- `apps/kaji/internal/state/backup_models_test.go`, `apps/kaji/internal/ui/desktop/workspace/provider_fallback_test.go`, `apps/kaji/internal/ui/mobile/thread/session_notes_test.go`, and `apps/kaji/internal/ui/mobile/pages/hosts_test.go`: verify state parsing, desktop and mobile fallback callouts across locales, and settings search indexing.
