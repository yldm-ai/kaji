# Agent Note: The fleet outlives its entry

Status: implemented

## Problem

[Every computer opens the whole fleet](2026-12-27-every-computer-opens-the-fleet.md), but a phone is paired with one of them. When that one sleeps or breaks, the phone loses all others with it, although they go on working. Pairing it with each computer by hand is what nobody does before it is too late.

## Decision

A device that is paired with one computer of a fleet can enter by any of them, with the same credential.

- **The daemons share their paired devices** in the fleet exchange (`FleetSync.Devices`): the digest of the credential, the name, the rights and the time of the last change. The latest change counts, and a revocation counts for good (`access_changes`). Links to the control pages, outside MCP clients and invitations stay on their computer.
- **Only the word of an owner counts**: a daemon takes devices from another one that is connected to it as its owner, never from an answer to its own request. Whoever is the owner could pair the same device there. Without this rule a worker could answer the control computer with a device that has all rights, and so get into every computer that it cannot sign in to.
- **Each daemon names its entry** (`FleetMember.EntryAddresses`, `EntryKey`): the addresses that a pairing code of it would carry ([A pairing knows several addresses](../feature/2026-12-27-pairing-with-several-addresses.md)), with that of its own Tailscale node, and its public key. The list of hosts passes both on to devices. While its Tailscale node starts, the fleet keeps the addresses it knows, for two minutes at most.
- **The app enters only over a connection that is encrypted to that key**, whatever the address, so another computer at the same address does not get the credential. It takes a Tailscale address with its own Tailscale node, which also reaches a computer that has just the ordinary Tailscale app.
- **The app keeps the entries** of each paired computer. When that computer fails twice in a row after a loss, or does not answer in time, the app asks all entries at once and goes to the first that takes its credential. A session on a third computer stays open, by way of the new entry. The saved list of computers does not change, and the next start tries the paired one first.
- **A computer that leaves the fleet** forgets the devices that were not paired with it.

## Alternatives considered

- **Pair the phone with every computer by one code**: no shared credentials. A computer that joins later would be missing, and rights would have to be changed and revoked on each.
- **Show the other entries as paired computers**: the app has everything for that. The list would show each computer twice, removing one would bring it back, and the phone would hold a connection to every computer all the time.
- **One address that moves**, by DNS or a floating IP: nothing to do in the app. It takes a service outside the fleet or a common network, and a phone is in neither.
- **Only the addresses of Kaji's own Tailscale nodes**: a second computer would have to be signed in for this alone, although most already listen where the phone can reach them.
- **Go back when the paired computer returns**: the view would jump under the user's hands. Both show the same fleet.

## Consequences

- Another entry needs a second computer that listens for other devices, whose own Tailscale node is signed in (`kaji daemon tailscale login`), or that [lets devices in at its Tailscale address](../bug-fix/2026-12-28-tailscale-works-off-wifi.md), as every computer on Tailscale does unless `tailnet_entry` is off. If all others listen on themselves only, the fleet is out of reach of the phone while its computer is away.
- Every paired device learns the addresses of all computers of the fleet.
- To revoke a device on one computer is to revoke it on all that are online, and on the others as soon as they are back.
- A computer that the others cannot sign in to, and that cannot sign in to them, neither gives nor takes devices.
- A phone needs to have been connected to its paired computer once since the entries exist.

## Verification

`packages/daemon/server/fleet_devices_test.go` pairs with a worker and enters by the others, changes and revokes rights elsewhere, repeats an older word about a revoked device, and offers a device without being the owner. `apps/kaji/internal/state/via_host_test.go` closes the computer that the phone was paired with, once while it shows that computer and once while it shows another.
