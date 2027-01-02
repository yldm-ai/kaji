# Agent Note: Cloud nodes work over the tailnet

Status: implemented

## Problem

The daemon reaches a [cloud node](2026-12-26-daemon-owns-cloud-nodes.md) over SSH at its public address. All files, commands and output of [builds in the cloud](../architecture/2027-01-01-the-brain-stays-local-and-the-cloud-builds.md) take that way. The owner wants them inside the private network, without adding and removing devices by hand.

## Decision

With `cloud_pool.tailscale` set, each new node joins the owner's tailnet as an ephemeral device and is used only at its address there. `packages/daemon/fleet/cloud/tailnet.go` holds it.

- **The daemon makes one key for each join**, from an OAuth client of the owner: for one device, ephemeral, with the tag of the nodes, good for ten minutes. The client's secret is a file on the daemon's computer, as the key of the GitHub App is, and no node gets it.
- **The key goes over SSH, not in the user data**, which programs on the machine can read at any time. So the first connection uses the public address: the wait for the boot, the disk check and the join. Tools, repositories, the installation of Kaji, its link and with it every build come after the join and use the tailnet.
- **There is no way back to the public address.** `Manager.target` is the one place that chooses, and a node that does not answer in the tailnet fails with the reason. A silent fallback would send the builds over the way that the setting is there to avoid.
- **A machine is not paid for when it cannot work.** Before the request the daemon checks that Tailscale runs on its own computer and that the OAuth client is accepted.
- **A machine that starts again joins again.** Tailscale removes an ephemeral device that is offline, so the old identity is given up at each boot.
- **The device is removed with the node**, with the same repetition as its token and deploy keys. Only an ephemeral device with the tag and the name of the node is removed. When the daemon cannot do it, Tailscale removes the device some time after it went offline.
- **A machine that builds an image does not join**, as the image would carry its identity.

## Alternatives considered

- **The key in the user data**: no public connection at all, and port 22 could be closed. Every program on the machine could read the key, and a repeated request for the machine has to carry the same one.
- **The daemon's own Tailscale node (`packages/relay/tailnet`) instead of the one of the computer**: nothing to install here. It dials only Kaji's port on purpose, while nodes are driven through the `ssh` program, which would need a proxy command into the running daemon.
- **Private addresses of the cloud's network (VPC peering or a VPN gateway)**: it differs for each provider, costs money and has to be set up before the first node.
- **One reusable key in the configuration**: no API and no OAuth client. It ends after 90 days at most, lets any number of devices in when it leaks, and cannot remove a device.

## Consequences

- The computer of the daemon needs the Tailscale app, signed in. The access rules of the tailnet have to let it reach port 22 of the tag.
- Port 22 stays open at the public address, for the daemon's key only, because a machine that starts again needs it.
- When two computers find no direct path, Tailscale relays the encrypted traffic through its servers.
- Nodes that were ready before the setting was made keep their public address until they start again.
- The EveryAPI token stays bound to the public address, from which the node still reaches the internet.
- `tailscale.com/client/tailscale/v2` comes into the daemon.

## Verification

- `tailnet_test.go` covers the order of the connections, no fallback, no machine without a working tailnet, a second join after a stop, the removal and its repetition, and the requests to the API.
