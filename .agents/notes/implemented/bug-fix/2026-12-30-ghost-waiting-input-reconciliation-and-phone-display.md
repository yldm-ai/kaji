# Agent Note: Ghost waiting-input reconciliation and phone Activity waiting cards

Status: implemented

## Problem

An idle standing bot home session (`kaji.bot_role=home`, `LastSequence=0`, no pending questions or permissions, no worker, no activity) was classified by `protocol.SessionHookState` as `waiting_input`, never reconciled or archived by the daemon, and counted as `Needs input` (`ControlWaiting`) on the phone Activity page even while control digest reported `Needs input: 0`. In addition, the phone's `ActiveHostName`, `RemoteHostName`, and `syncHubHosts` did not pass host names through `ReadableHostName`, so a waiting row with no message preview rendered only a container hash and session ID (`842f574b78da se-e1a532ef`) as its visible body, and deck waiting cards did not display their age.

## Decision

- **Standing bot sessions with no messages yet are `done`, not `waiting_input`.** In `packages/protocol/event_webhook.go`, `waitsForInput` excludes `LastSequence == 0` when `kaji.bot_role` is `"home"` or `"group"`. Queued messages, open permissions, open questions, and `Progress.Needs` still take precedence so genuine waits on bot home sessions report `needs_input` or `waiting_input` as appropriate. This narrows the `LastSequence == 0` rule in [finished sessions leave the list](../feature/2026-12-26-finished-sessions-leave-the-list.md).
- **Stale `waiting_input` sessions without pending questions reconcile through the supported session state path.** `session.Manager.ReconcileStaleWaitingInput` settles idle `waiting_input` sessions that have no pending permission, pending question, `Progress.Needs`, proposal, queued message, or paused/blocked/budget-limited goal after `archive_finished_after` (falling back to `StaleWaitingInputAfter = 24h`):
  - Sessions with a stale cut-turn `LastError` or `Limits.Stop` clear those markers, record `Finish` when `LastSequence > 0`, and persist via `SaveSession` + `broadcastUpdate` (`done`).
  - Unused archivable non-bot sessions (`LastSequence == 0`, not pinned, snoozed, or referenced by schedules/workflows) archive via `SaveSession` + `releaseIdleRuntime` + `broadcastUpdate` (`archived`).
  - `Daemon.reconcileStaleWaits` runs immediately at daemon startup (before the 10-minute archive startup delay) and on every `recheckWaits` pass, alongside `ExpireRequest`. This extends [over sessions are reclaimed](../feature/2026-12-29-over-sessions-are-reclaimed.md).
- **Phone Activity and All Sessions `Needs input` counts match control `needs-input`.** `ControlRow.taskStatus` and `state.CategoryOf` map `HookStateWaitingInput` (no pending permission, pending question, or `Progress.Needs`) to `TaskDone` / `SessionsDone` instead of `TaskNeedsInput` / `SessionsNeedsInput`, and `ControlRow.Waits` includes rows whose `Status == TaskNeedsInput` (such as `Progress.Needs`). This partly supersedes [the phone sorts its sessions by the status in the task ledger](../feature/2026-12-27-the-phone-sorts-sessions-by-ledger-status.md), where `waiting_input` sessions without open requests were counted under `Needs input`.
- **Host names always resolve through `ReadableHostName`, and waiting cards/rows always show plain question or task text, readable host, and age.** `ActiveHostName`, `RemoteHostName`, `syncHubHosts`, background/swapped/copied remote hosts, and `phone.HostLine` resolve container-ID names through `ReadableHostName(name, url)`. Waiting rows in `control_rows.go` render plain question text, `Progress.Needs` text, or a plain task title (never empty so `StatusLine` is never the sole body), deck `RequestCard`s show age alongside request kind and strip markdown from question text, and tapping either a waiting card or a waiting row opens the exact conversation (including remote host sessions).

## Alternatives considered

- **Manual one-off database repair for `se-e1a532ef` only.** Rejected because any freshly opened idle bot home session (`OpenOnly`) or cut turn would recreate the same ghost state on every host; fixing protocol classification and running startup/periodic reconciliation repairs existing and future ghosts through the supported state path.
- **Keep `HookStateWaitingInput` inside Activity's `Needs input` filter and only special-case bot home sessions.** Rejected because control digest `NeedsInput` and `kaji control sessions --needs-input` only count real `needs_input` waits (open permissions, questions, or `Progress.Needs`); leaving other `waiting_input` states in Activity's `Needs input` chip preserves the count mismatch between phone Activity and control digest.
- **Archive unused `LastSequence == 0` sessions inside `archiveFinishedSessions`.** Rejected because `archiveFinishedSessions` specifically acts on sessions with `Finish != nil` and keeps active unstarted sessions separate; running stale `waiting_input` reconciliation in `reconcileStaleWaits` (at startup and in `recheckWaits`) keeps the contracts separate and avoids delaying startup repair behind the 10-minute archive timer.

## Consequences

- **Benefits**: Idle bot home sessions no longer appear as ghost `waiting_input` entries in control digests or phone Activity; stale `waiting_input` ghosts reconcile automatically on daemon startup and periodic passes; phone Activity `Needs input`, tab dot `Waiting()`, All Sessions `Needs input`, and control digest `NeedsInput` agree; waiting cards and rows always show readable host names, age, and plain question or task text, and tap straight into the conversation.
- **Costs / trade-offs**: Sessions with a paused goal or no messages yet (`HookStateWaitingInput`, no pending question or `Progress.Needs`) now appear under `Done` / `All` on the phone instead of `Needs input` / `Active`; they remain visible in `All` and search and keep their `waiting_input` state in the CLI and task ledger.

## Verification

- `packages/protocol`: `TestSessionHookStateBetweenTurns` covers idle bot home/group sessions (`done`), bot home with pending question (`needs_input`), and bot home with queued message (`waiting_input`).
- `packages/daemon/agents/session`: `TestReconcileStaleWaitingInput` covers stale cut-turn `LastError` reconciliation, stale unused `LastSequence == 0` archiving, threshold gating, and preserving active `Progress.Needs`.
- `packages/daemon/server`: `TestGhostWaitingInputBotHomeAndStaleReconcile` reproduces `se-e1a532ef` plus a stale unused `waiting_input` session against a control center and verifies `ControlDigest.NeedsInput == 0` and `waiting_input == 0`.
- `apps/internal/state`: `TestControlGhostBotHomeWaitingInputMatchesNeedsInput`, `TestControlClassifies`, `TestControlCountsAddUp`, `TestSessionCategoriesAddUp`, and `TestActiveAndRemoteHostNamesAvoidContainerIDs`.
- `apps/internal/ui/phone/pages`: `TestGhostBotHomeNotShownAsWaitingInput` and `TestWaitingCardsShowPlainQuestionHostAgeAndOpenConversation`.
