# Agent Note: New cloud nodes sync to workers and the phone's Hosts view

Status: implemented

## Problem

When the control computer added a new cloud node (such as an Azure node), the phone's Hosts / Cluster view could stay stale and omit it:

- **One-way worker links never pulled `FleetSync.Others` on change.** The control computer broadcasts `hub.hosts.changed` over every connected client, including each worker's outbound host link, and runs `Fleet.round()` only over its own outbound links. A worker that the control computer could not dial back ignored `hub.hosts.changed` in `handleLinkEvent`, and even a wake on the worker skipped calling the control computer because `Fleet.round()` suppresses exchanges when the worker's own state hash did not change (`heard[id] == now`). Cloud nodes therefore waited up to `fleetInterval` (2 minutes) or until an unrelated local change occurred.
- **`Nodes.Refresh()` and `Nodes.Watch` never reloaded `HubHosts` or `entryLinks`.** Pull-to-refresh on the phone's Hosts tab and host detail page only polled status, machine metrics, placement, and versions for already-known hosts. Even when `PlacementStatus` (proxied live to the control computer) already listed the new cloud node, `Nodes` never refreshed `HubHosts`.
- **`RefreshTunnelsAndHub` coupled host discovery to slow unrelated RPCs, and background/resume paths missed `ListHubHosts`.** `refreshTunnelsAndHub` ran seven sequential RPCs under one 10-second timeout and discarded `HubHosts` if an earlier call timed out or never retried. `runBackgroundHost` handled `hub.hosts.changed` pushes for `Via` entries without fetching `ListHubHosts` on connect or reconnect. Returning from mobile background on a surviving connection probed liveness without reloading `HubHosts`. Finally, `handleHostExtEvent` applied `hub.hosts.changed` without verifying `s.Client() == cl`, allowing a closing client to overwrite `HubHosts` and bump `hubHostPushes`.

## Decision

- **Pull from linked hosts on `hub.hosts.changed`.** `hub.Fleet.Pull(hostID)` marks `hostID` in a pending pull set and wakes the fleet loop; `Fleet.round()` forces an exchange for pulled peers even when the local state hash is unchanged, coalescing bursts across `fleetSettle`. `Daemon.handleLinkEvent` calls `Pull(hostID)` when `hub.hosts.changed` arrives from the current control computer, or when the pushed host list contains a non-disabled `ServerID` unknown to `LinkManager.Knows`.
- **Dedicated `RefreshHubHosts()` path with push-order safety.** `AppState.refreshHubHosts()` fetches `cl.ListHubHosts` (and `entry.ListHubHosts` when connected via an entry) under its own timeout and coordinates with `hubHostPushes` and `entryLinkPushes` so pushes and newer refreshes always win over older in-flight reads, matching [the phone opens the whole fleet from any computer](2026-12-29-the-phone-opens-the-whole-fleet-from-anywhere.md).
- **Reload hub hosts on Hosts-view refresh, watch start, and placement mismatch.** `Nodes.Refresh()` (pull-to-refresh) and `Nodes.addWatcher()` call `refreshHubHosts()`. Periodic 1-second ticks do not poll `ListHubHosts` directly, but when `refreshPlacement()` receives a `ServerID` absent from `Nodes.List()`, it triggers `refreshHubHosts()` (rate-limited by `hubSyncCooldown`).
- **Keep `Via` entries and background-resumed connections fresh, and ignore stale clients.** `runBackgroundHost()` fetches `ListHubHosts` on connect/reconnect and queues `hub.hosts.changed` pushes behind the initial snapshot. `checkConnections(true)` triggers `RefreshHubHosts()` when a surviving connection answers its resume probe. `handleHostExtEventFrom(cl, sm)` ignores `hub.hosts.changed` (and client/tunnel change events) once `s.Client() != cl`.

## Alternatives considered

- **Synthesizing nodes directly from `PlacementStatus` in `Nodes.List()`.** That would show a card before `HubHosts` updated, but the phone still needs the `ConnectedHost` entry (from `HubHosts`/`entryLinks`) to route sessions, open details, and list the computer in `Computers` and `RemoteSessions`. Refreshing `HubHosts` fixes the real source of truth for all views at once.
- **Polling `ListHubHosts` on every 1-second `Nodes.watchTick()`.** Simple, but adds an unnecessary RPC every second while the Hosts tab is open. Checking `PlacementStatus` for missing `ServerID`s plus refreshing on pull-to-refresh, watch start, and resume keeps steady-state overhead at zero.
- **Having the control computer push `FleetSync` over inbound client connections.** Reversing RPC initiation over an inbound WebSocket would change the wire contract established in [joining once meshes the fleet](../feature/2026-12-26-joining-once-meshes-the-fleet.md) and [every computer opens the fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md). Having the worker pull on `hub.hosts.changed` reuses the existing `MsgHubFleetSyncReq` RPC and `fleetSettle` debouncing with no protocol change.

## Consequences

- Workers linked one-way to the control computer (e.g., behind NAT) now learn of new, updated, and removed cloud nodes within `fleetSettle` (~300ms) instead of waiting up to `fleetInterval` (2 minutes).
- Control computer host-list broadcasts trigger one coalesced `MsgHubFleetSyncReq` from workers that have a link to control; control does not pull back because `h.ServerID != control` and all reported `ServerID`s are already known.
- Pull-to-refresh, tab entry, background resume, and `PlacementStatus` mismatch all heal missed `hub.hosts.changed` pushes on phones and desktops without polling `ListHubHosts` every second.

## Verification

- `TestNewCloudNodeSyncsToWorkerWithoutReverseLink` in `packages/daemon/server/fleet_entry_test.go`: verifies that adding and removing a cloud node on the control computer syncs automatically to a one-way linked worker and pushes `hub.hosts.changed` to a paired phone without manual `Exchange()`.
- `TestNodesRefreshFetchesNewCloudNode`, `TestNodesPlacementMismatchRefreshesHubHosts`, `TestStaleClientHubHostsPushIgnored`, and `TestRefreshHubHostsKeepsNewerPush` in `apps/internal/state/nodes_sync_test.go` (run in CI where private app modules are available).
