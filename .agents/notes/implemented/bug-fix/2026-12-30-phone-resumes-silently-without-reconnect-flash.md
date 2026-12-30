# Agent Note: Phone resumes silently without reconnect or offline flash

Status: implemented

## Problem

Minimizing and reopening the phone app reliably flashed "Offline", "Connecting", or "Reconnecting" even when the computer was reachable the whole time. Four gaps combined behind the existing [regain grace](./2026-12-29-a-lost-connection-is-not-offline-yet.md) and [parallel wake dial](./2026-12-27-dial-beside-the-check-after-sleep.md):

1. **Grace timers expired while the app was suspended.** `regainGrace` (20s) and `RemoteStale` ran unconditionally during `LifecycleBackground`. When iOS killed a socket in the background and the user reopened later, `regaining` had already flipped to `false` and background hosts had promoted to `RemoteOffline`, painting the offline bar before the foreground lifecycle pass ran.
2. **Parallel replacement tore down the live status.** `checkConnection` dialed a fresh `relay.Transport` beside the probe, then called `redial(1)` -> `dialHost`, which immediately cleared `s.client` and set `ConnStatus` to `"connecting"` before running `Connect` and `SubscribeSessionEvents`.
3. **Resumed reconnects stalled or waited on backoff.** A dial started in `LifecycleBackground` and frozen by OS suspension left `s.client == nil` with `waiting == false`, so `checkConnections` skipped it on reopen and waited up to the 10-second connect timeout. When iOS delivered `ECONNRESET`/`EOF` right after foregrounding, `scheduleReconnect` slept 500–1000ms of jittered backoff on attempt 1.
4. **Surface indicators flashed during brief resume reconnects.** Even while `regaining` suppressed `OfflineBar`, `ShownStatus()` returned `"connecting"` and several chrome surfaces read raw `ConnStatus` (`hostScope`, `OnlineComputers`, `hostAction`, `Control.Deck`, `Nodes.Refresh`, `timelineSyncStatus`, and immediate `TimelineUpdating` pills on fast catch-ups).

## Decision

- **Hot-swap silently dead active-host connections (`replaceHost`).** When `checkConnection` dials a replacement `relay.Transport` before the probe pongs, `replaceHost` runs `cl.Connect` and `subscribeSessionEvents` on the replacement client first, then atomically swaps `s.client`, increments `reconnectSeq`, posts `commitHostConnect` (updating `shownDial` before releasing the swap lock), and closes the old client. `ConnStatus` stays `"connected"` throughout. Background host sessions keep the `keepReady` + `Drop` path because `RemoteStale` already avoids flashing offline.
- **Pause grace countdowns in `LifecycleBackground`.** Entering `LifecycleBackground` stops `regainStop` and `silentStop` timers without clearing their flags, pauses `markStaleRemoteHosts`, and keeps `hostUnreached` at `RemoteStale` without promoting to `RemoteOffline`. Leaving `LifecycleBackground` re-arms active timers and refreshes `regainRemoteHosts()`.
- **Add `silentGrace` (5 seconds) scoped strictly to background/resume drops.** A connection drop that occurs while `inBG` is true or within `silentGrace` of leaving `LifecycleBackground` sets `silent = true` alongside `regaining = true`. While `silent` is true, `ShownStatus()` returns `"connected"` and `SilentResuming()` returns `true`. `silent` clears on reconnect, host switch, `silentGrace` expiry (falling back to `"connecting"` until `regainGrace`), or actionable failures (`connFailed` with `!again || help != ""`). Ordinary foreground drops keep `silent = false` and still report `ShownStatus() == "connecting"`.
- **Dial immediately on resume.** `dialHost` and `LifecycleBackground` entry track `dialInBG` for any in-flight dial that was exposed to background suspension; `checkConnections(true)` immediately triggers `redial(1)` on reopen instead of waiting for a 10-second timeout. `scheduleReconnect` uses `delay = 0` on attempt 1 within `silentGrace` of leaving `LifecycleBackground`.
- **Keep `ConnStatus` and `phone.Online` truthful while driving status chrome from `ShownStatus()` / `SilentResuming()`.** `OnlineComputers`, `hostScope`, `hostAction`, `Control.Deck`, `Control` empty/near states, `timelineSyncStatus`, `ConnProblem`, and `Nodes.Refresh` preserve the connected view during `SilentResuming()`. `phoneThread.syncStatus` delays `TimelineUpdating` by 500ms while showing `TimelineSyncFailed` immediately. Real writes continue to observe `ConnStatus` / `s.Client()`.
- **What is open asks again after a hot swap.** Subscriptions and requests end with the connection they were made on, and a swap changes only `ConnGen`, not `ConnStatus`. Effects that load or subscribe therefore read `AppState.Connected()`, which `phone.Online` uses too: it follows both, so they run again for every new connection. An effect that reads `ConnStatus` alone would keep what it had and never hear of a change again.

## Alternatives considered

- **Make `phone.Online(app)` return `true` during `SilentResuming()`.** Rejected because reactive effects across the phone UI watch `phone.Online(app)` to re-fetch data after a reconnect (`commitPage`, notifications), and keeping `phone.Online` tied to `ConnStatus` preserves the invariant that anything that sends checks the real socket.
- **Make all drops (including foreground drops) silent for 5 seconds.** Rejected because an unexpected foreground drop while actively using the app should still tell the user it is reconnecting, and existing UI contracts (`TestAComputerThatStaysAwayIsOffline`, `ConnectionReason`, `TestPhoneStopIsOffWhileTheHostIsAway`) assert immediate `"connecting"` / disabled-action behavior on foreground drops.
- **Keep sockets alive in the background with iOS background modes.** Rejected as incompatible with App Store rules and battery life; prior decision in [A lost connection is not offline yet](./2026-12-29-a-lost-connection-is-not-offline-yet.md) already ruled this out.

## Consequences

- Reopening the phone app after a short or long minimize no longer flashes "Offline", "Connecting", "Reconnecting", or "Updating messages" when the computer is reachable.
- If the computer actually went offline while the app was minimized, the header and status chrome stay calm for 5 seconds (`silentGrace`), then show "Connecting" until 20 seconds (`regainGrace`), then show "Offline". Actionable errors (revoked pairing, local-network denial) still appear immediately.
- Tapping an action during the brief `SilentResuming()` window before the socket finishes reconnecting still guards on the live `s.Client()` / `ConnStatus`, so nothing is silently sent into a dead socket.
- Updates facts in [A new connection is dialed beside the check of the old one](./2026-12-27-dial-beside-the-check-after-sleep.md) (active-host hot-swap via `replaceHost`) and extends [A lost connection is not offline yet](./2026-12-29-a-lost-connection-is-not-offline-yet.md) (`silentGrace` and background timer pause). Extended to cover online host switches during session navigation in [Phone session navigation keeps connection without offline flash](./2026-12-30-phone-session-navigation-keeps-connection.md).

## Verification

- `TestSilentHotSwapAfterMinimizeNeverDropsConnStatus`: verifies `replaceHost` replaces a silently dead connection after minimize + reopen without `ConnStatus`, `ShownStatus`, or `Unreachable` ever leaving connected.
- `TestCanvasGoesOnAfterSilentHotSwap`, `TestPRActivityLoadsOnceConnected` and `TestPhoneCommitWaitsForTheConnection`: verify that an open canvas, the activity of a pull request and the commit page subscribe or load again after a hot swap that never left `connected`.
- `TestFrozenBackgroundDialRedialsImmediatelyOnReopen`: verifies an in-flight dial hung in `LifecycleBackground` is replaced immediately on reopen without waiting for the 10-second connect timeout or flashing.
- `TestMinimizeLongDropReopenSilentResume`: verifies an hour-long minimize with dropped active and background sockets never expires to offline, preserves `OnlineComputers`, and reconnects silently on reopen.
- `TestPostReopenResetDialsImmediatelyWithoutFlash`: verifies a socket drop immediately after reopen skips attempt-1 backoff and stays silent.
- `TestMinimizeUnreachableHostEventuallyShowsConnectingThenOffline`: verifies the 5s `silentGrace` -> `"connecting"` -> 20s `regainGrace` -> `Unreachable()` progression when the host truly stays away.
- `TestControlMinimizeReopenNoOfflineOrConnectingFlash` and `TestPhoneSyncStatusSkipsBriefUpdating`: verify phone UI surfaces stay steady across minimize/reopen and fast catch-ups while still degrading on genuinely unreachable hosts or slow catch-ups.
