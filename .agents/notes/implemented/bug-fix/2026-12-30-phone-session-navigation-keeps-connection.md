# Agent Note: Phone session navigation keeps connection without offline flash

Status: implemented

## Problem

On the phone app, tapping into a session detail could flash offline and trigger a reconnect, and returning to the session list or switching back to an online host could flash offline or reconnect again. Four defects combined:

1. **Stale invitation token on `s.clientHost` broke connection reuse.** When a phone paired via an invitation link, `adoptIssuedCredential` saved the issued device token in `s.issuedTokens` and `s.Hosts`, but `dialHost` still wrote the redeemed invitation token into `s.clientHost` (and `adoptIssuedCredential` did not update `s.clientHost.Token` or an in-flight dial). Later `ConnectHost(savedHost)` calls failed `canReuseHost` because `hostKey` compares `Token`, tearing down a healthy socket and dialing anew.
2. **Incomplete host-match reuse and duplicate in-flight dials.** `connectionHostsMatch` rejected same-host entries when one side omitted `ServerID` and the other carried the live daemon's `ServerID`. Separately, a second `ConnectHost` for a host already mid-dial canceled the in-flight attempt and restarted it.
3. **Non-atomic `dialHost` UI commit and ungraced online host switches.** `dialHost` updated `ActiveHostID` inside `s.Scope.Batch` and set `ConnStatus = "connecting"` outside the batch. `watchLost` fired twice: first with `(newHost, "connected")`, falsely setting `up = true` for the new host, and then with `(newHost, "connecting")`, falsely stamping `LostAt = cx.Now()` and surfacing offline/connecting chrome. Even once batched, switching to a host already known online cleared regain grace immediately, flashing `OfflineBar` and "Connecting"/"Offline" status chrome during the switch.
4. **Slow `via` handoff behind background listing RPCs.** Switching from a paired entry host to a linked fleet host opens a `via` tunnel through the entry host's background client (`viaDialer`). `runBackgroundHost` did not call `setBackgroundClient(..., true)` until all five sequential list RPCs completed, stalling `via` session navigation for seconds.

## Decision

- **Keep `s.clientHost` and in-flight dial state aligned with issued credentials.** `adoptIssuedCredential` updates `s.clientHost.Token` and `s.dialingHost.Token` under `s.mu` whenever the host ID matches, and `dialHost` / `replaceHost` apply `s.issuedTokens[host.ID]` before storing `s.clientHost`. `canReuseHost` also normalizes empty or invitation tokens against `s.issuedTokens[host.ID]` before comparing entries.
- **Accept live `ServerID` confirmation and deduplicate active dials in `canReuseHost`.** `connectionHostsMatch(current, requested, liveServerID)` treats an empty `ServerID` on one side as matching only when the non-empty side equals `liveServerID`, while still rejecting conflicting non-empty `ServerID` values or differing connection parameters. `dialHost` records `s.dialingHost` / `s.dialingSeq` (cleared in its `defer`, `shutdown`, and `RemoveHost`) so a duplicate `ConnectHost` for the same host while a non-repairing dial is actively connecting (`dialingSeq == reconnectSeq && retrySeq != reconnectSeq`) returns without canceling the dial. Explicit `Reconnect()` bypasses `canReuseHost` and continues to redial.
- **Commit `dialHost` UI state atomically and grant calm grace (`silentGrace` + `regainGrace`) when switching to a known-online host.** `dialHost` posts `ActiveHostID`, list swaps, `SyncBackgroundHosts`, `dialed`, and `ConnStatus = "connecting"` inside one `s.Scope.Batch` so `watchLost` observes a single transition. Before `swapHostLists` clears linked-host signals, `dialHost` records `s.switchingOnline = s.isHostKnownOnline(shown)` from `RemoteSessions` (non-`RemoteOffline`, by ID or `ServerID`) and `linkedHosts()` (`Status == "online"` for `via` entries). When `watchLost` sees `id != host` with `switchingOnline` true and `status != "connected"`, it calls `s.startRegain(true)`, reusing the 5-second `silentGrace` and 20-second `regainGrace` from [Phone resumes silently without reconnect or offline flash](./2026-12-30-phone-resumes-silently-without-reconnect-flash.md) and [A lost connection is not offline yet](./2026-12-29-a-lost-connection-is-not-offline-yet.md). Switching to an already-offline host leaves `switchingOnline` false and ends regain grace immediately.
- **Register background clients immediately after `Connect` succeeds.** `runBackgroundHost` calls `s.setBackgroundClient(host.ID, cl, true)` right after `cl.Connect` succeeds (before the five list RPCs) and unconditionally calls `s.setBackgroundClient(host.ID, cl, false)` before closing `cl`, letting `viaDialer` open linked-host tunnels without waiting on background list hydration.

## Alternatives considered

- **Suppress `OfflineBar` globally on every host switch.** Rejected because switching to a host that is already known offline should still show offline status truthfully instead of masking it for 5–20 seconds.
- **Remove the `ActiveHostID`-keyed `core.Dynamic` wrapper in `apps/internal/ui/phone/shell/shell.go`.** Rejected because `hostShell` intentionally resets per-host scroll offsets and focus across computers (verified by `TestAnotherComputerHasPagesOfItsOwn`) and keeps per-host persisted keys isolated; fixing connection reuse and atomic calm switching eliminates unnecessary reconnects and flashes without breaking per-host shell isolation.
- **Reuse the same `*client.Client` across distinct daemons by hot-swapping handlers.** Rejected because `client.readLoopDecoder` holds `&c.handlers` directly without locking on the hot path, and distinct daemons require distinct authenticated connections.

## Consequences

- Tapping into a session detail on the active paired host and returning to the session list keeps the existing `*client.Client` and `ConnGen` unchanged with zero offline flash.
- Tapping a session on an online saved or linked fleet host switches cleanly without stamping a spurious `LostAt` or flashing `OfflineBar` or "Connecting"/"Offline" chrome, and `via` tunnels no longer stall behind background list RPCs.
- If a host that looked online actually becomes unreachable during the switch, the UI degrades cleanly through `silentGrace` (5s -> `"connecting"`) and `regainGrace` (20s -> unreachable), and actionable refusals end the grace immediately.
- `ConnStatus` and `phone.Online(app)` remain tied to the real socket state, so writes remain guarded until the new host connects.
- Extends [Phone resumes silently without reconnect or offline flash](./2026-12-30-phone-resumes-silently-without-reconnect-flash.md) to cover online host switches during session navigation.

## Verification

- `apps/internal/state/connection_reuse_test.go`: `TestConnectHostReusesPairedHostAfterIssuedCredential`, `TestConnectHostReusesSameHostWhenServerIDPopulated`, `TestConnectHostDeduplicatesInFlightDial`, and `TestSwitchingToOnlineHostStaysCalmWithoutOfflineFlash` (saved hosts, paired entry to linked `via` host and back, and graceful fallback when a target drops mid-switch).
- `apps/internal/uitest/phone/sessions_page.go` and `apps/companion/scenarios_test.go`: `TestKajiMobileSessionNavigationNoReconnect` verifies same-host Activity -> session detail -> Back, All Sessions -> session detail -> Back, and cross-host linked fleet session detail -> Back with zero reconnects on same-host navigation, zero `phone-offline` bar, and zero `ShownStatus`/`Unreachable`/`LostAt` flashes, and captures screenshots when run on a native iOS Simulator target (`nsgo test -target ios-sim ./apps/companion -run TestKajiMobileSessionNavigationNoReconnect`).
- Full iOS Simulator run and simulator screenshot capture must be executed on a macOS/Xcode host before TestFlight.
