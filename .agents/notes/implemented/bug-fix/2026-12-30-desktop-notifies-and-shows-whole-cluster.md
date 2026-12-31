# Agent Note: Desktop notifications, Fleet, and office roster cover the whole cluster

Status: implemented

## Problem

While Kaji maintained background connections and remote host snapshots for non-active computers, four desktop surfaces still treated only the active computer as live:

1. `runBackgroundHost` in `apps/internal/state/hosts_ext.go` registered no attention handlers (`OnSessionAttention`, `OnTerminalAttention`, `OnAutomationAttention`) and sent no `ClientHeartbeat`, so a permission prompt, question, finished turn, terminal prompt, or automation alert on a background host never produced a desktop notification.
2. `FleetScreen` (`apps/internal/ui/screens/fleet.go`) and `fleetKanbanBoard` (`apps/internal/ui/screens/fleet_boards.go`) read `app.Workspaces` and `app.Sessions` only, omitting workspaces, KPIs, arena groups, and Kanban cards on other hosts.
3. The office roster (`apps/internal/ui/office/studio.go`, `apps/internal/ui/screens/company/studio_control_room.go`) read `app.Bots.SortedBots()` and `app.Sessions` only, and `RemoteHost` never hydrated remote bots.
4. Desktop `UsageDialog` (`apps/internal/ui/screens/usage.go`) never set `UsageFleet.Host` to `UsageAllHosts`, unlike [the fleet usage view](../../implemented/feature/2026-12-29-the-phones-usage-page-is-about-the-whole-fleet.md) on the phone.

## Decision

- **Background-host presence and notifications**: `runBackgroundHost` sends `presenceTracker.backgroundHeartbeat()` on connect and whenever the active presence loop wakes `kickBackgroundHeartbeats()`. `backgroundHeartbeat()` copies the device's visibility and activity timestamps while clearing `FocusedSessionID`, `SplitSessionID`, and `FocusedTerminalID` because the user is never focused on a session or terminal of a non-active computer. `runBackgroundHost` wires `OnSessionAttention`, `OnTerminalAttention`, and `OnAutomationAttention` into host-scoped handlers (`handleSessionAttentionOn`, `handleTerminalAttentionOn`, `onTerminalAttentionOn`, `handleAutomationAttentionOn`) that skip events whose `hostID` or `ServerID` matches the active host, prefix titles with the host name, tag permission `livePress` actions with the remote host's `ServerID`, route notification replies and permission answers through `backgroundClient` / `callRemoteHost`, and retire notifications when remote session attention clears in `initNotificationRetirement`. Retirement reads `RemoteHosts()` and not every entry of `RemoteSessions`: the entry of a link that a direct session hides is not polled, so its list says nothing about what waits now. A session that leaves the active list because the user switched computers keeps its notification while it waits on the computer it stayed on (`waitsElsewhere`). An automation notification remembers the host it came from (`automationNotices`), and a press opens Automations there.
- **Computers that only a daemon is linked to**: the app has no connection to them and lists them through its daemon, so no event comes from there. `tellOfLinkedHost` compares each new list with the one before and tells what began to wait since, with the settings, mutes and snoozes of the app (`newAttention`). The first list is no news. On a phone the look in the background does the same for them (`BackgroundRefreshState.look`). A request counts from its own time, because `AttentionTimestamp` is only set for what ended: before, the look in the background never told of a permission or a question.
- **Cluster-wide Fleet**: `FleetScreen` wraps active and remote workspaces in `fleetWorkspace` keyed by `ws.ID` (active) or `state.RemoteHostKey(hostID, ws.ID)` (remote). Session stats, KPIs, active lanes, arena groups, and Kanban cards include all reachable remote hosts and badge each remote row/card with its host name. Offline remote hosts remain visible at the bottom with an Offline badge, are excluded from live KPIs and arena groups, and have board move controls disabled. Opening a remote lane calls `OpenHostWorkspace`, and moving a remote workspace calls `SetHostWorkspaceBoardStatus`.
- **Cluster-wide office roster**: `RemoteHost` stores `Bots` and `BotsFetched`, hydrated by `runBackgroundHost` (`ListBots` + `OnBotChanged`) and `pollRemoteHost` (`MsgBotListReq` on a 1-minute cadence), and preserved across `swapHostLists`. `BotsState.ClusterSortedBots` and `MergeRemoteControlRoster` merge online remote bots and standalone sessions with `HostID`/`HostName` into the Studio lounge, staff summary, and Control Room roster. Actions on remote roster entries route through `OpenSession`, `OpenHostBot`, `CommandSession`, `ResolvePermission`, `AnswerQuestion`, and `abortSession`.
- **Fleet and the office group sessions as the control digest does**: the Running and Attention KPIs and the rows of the control room follow `protocol.SessionHookState`. A session that asks in the middle of its turn counts once, as waiting, and one that reported a need waits with the text of that need. The room deviates in two places, where a row would hide something: a finish that was not read is Ready, and a turn that was cut off is Failed, although the digest has them as `done` and `waiting_input`.
- **Cluster-wide desktop Usage**: `UsageDialog` shares `state.UsageFleet` with the phone page, defaulting to `UsageAllHosts` on open, exposing a `usage-host-select` picker whenever remote hosts exist, rendering a `usageMachines` drill-down on Resources when `All computers` is selected, and resetting `UsageFleet.Host` to `""` on close.

## Alternatives considered

- **Forward all remote attention events through the active daemon**: rejected because saved background hosts may not be hub-linked to the active daemon (for example, independent saved computers or cloud nodes), and direct background sessions already stream session and workspace updates.
- **Send the attention events of linked computers on to the clients of the daemon**: it comes at once instead of with the next list, and the daemon picks one device. It needs a new field for the computer in the event, a plan of who is told over two daemons, and does nothing with older ones, while the lists are already there.
- **Aggregate Fleet and Control Room state on the active daemon**: rejected for the same reason as [the fleet usage view](../../implemented/feature/2026-12-29-the-phones-usage-page-is-about-the-whole-fleet.md) — a daemon does not know every saved host the desktop connects to, and older daemons would lack the aggregated RPC.

- **Group by `SessionStateBucket`, as the sidebar and Home do**: rejected because it depends on what the user has read and leaves out reported needs, so the KPIs and `kaji control digest` would go on naming different numbers for the same fleet.

## Consequences

- A notification about a computer that only a daemon is linked to comes up to 15 seconds after the request, names no detail of it and has no buttons for the answer. Several desktop apps that are connected to that daemon all show it, and it leaves all of them once it is answered.
- Desktop clients with many saved background hosts send periodic presence heartbeats to each connected background daemon (already throttled by the presence loop) and list bots once per connect or per minute when hub-polled.
- Clicking a remote Fleet lane or office bot without an active session switches the active host to that computer; answering a permission/question or commanding/stopping a remote session acts in place without switching hosts.
- `visibleRemoteHosts` picks one entry for each `ServerID`, also when a computer was saved twice (by its address and by pairing). Before, two saved entries of one computer doubled its workspaces in Fleet and its tokens and cost in Usage.
- An automation notification that is pressed after the app was restarted opens Automations on the active host, since its ID does not name a host.
- Duplicate notifications are avoided when a host appears both as active and as a saved entry by checking both `ActiveHostID` and `ServerInfo.ServerID`.

## Verification

- `apps/internal/state/background_host_notifications_test.go`: `TestDesktopNotifiesForBackgroundHost` (two real daemons, background permission notification with host prefix + remote `ServerID`, notification action resolution) and `TestBackgroundHostBotsAndBoardStatus` (remote bot hydration, live `OnBotChanged`, and `SetHostWorkspaceBoardStatus`). `TestNoticeStaysForAComputerReachedTwoWays`, `TestNoticeStaysWhenTheUserGoesToAnotherComputer`, `TestAutomationNoticeOpensItsComputer`, `TestPressedTerminalWaitsForItsComputer` and `TestFailedMoveKeepsANewerOne` cover what the first version missed.
- `TestDesktopNotifiesForALinkedHost` there links two real daemons and connects the app to one, and `TestThePhoneIsToldOfRequestsAndLinkedComputers` in `background_refresh_test.go` does so for the look in the background.
- `apps/internal/state/remote_sessions_test.go`: `TestComputerSavedTwiceShowsOnce`.
- `apps/internal/ui/screens/fleet_cluster_test.go`: `TestFleetShowsClusterWideWorkspacesAndKPIs`, and `TestFleetCountsLikeTheControlDigest`, which counts one list with both.
- `apps/internal/ui/screens/usage_cluster_test.go`: `TestDesktopUsageDefaultsToAllComputersAndShowsClusterMachines`.
- `apps/internal/ui/screens/company/cluster_roster_test.go`: `TestMergeRemoteControlRosterIncludesOnlineClusterBotsAndSessions`.
- `apps/internal/ui/screens/company/studio_control_room_test.go`: `TestSessionsStandWhereTheDigestHasThem`.
- `apps/internal/ui/office/studio_cluster_roster_test.go`: `TestControlRoomOverlayShowsClusterRosterWithHostNames`.
- `apps/internal/uitest/hosts/placement.go` (`DesktopClusterFleetAndUsage`, registered as `TestKajiDesktopClusterFleetAndUsage` in `apps/ade/scenarios_test.go`): two real linked daemons exercising desktop Fleet and Usage end to end.
