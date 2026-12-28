# Agent Note: Tailscale works off Wi-Fi

Status: implemented

## Problem

A phone paired over Tailscale connected on Wi-Fi and not on cellular. No local address was involved: the pairing named the address of the computer's own Tailscale node. Three gaps added up.

- Tailscale binds its sockets to the interface of the default route and opens them again when that changes. On iOS it relies on the app to name the interface (`netmon.UpdateLastKnownDefaultRouteInterface`), and Kaji did not. Its fallback looks for a default route with a gateway, which a point-to-point interface such as cellular need not have, and with a VPN it can take the interface the VPN was started on. This was read from the code of Tailscale, not measured on a phone. Without a usable default interface it does not open the sockets again.
- Once the app knew the addresses of a computer, it went to those on Tailscale by the system instead of its own node. That works only while a Tailscale app is connected on the phone.
- A daemon that listens on the loopback interface, which is the default, is no entry to its fleet unless its own node is signed in, although the computer may be on Tailscale already.

## Decision

- **The embedded node on iOS tells Tailscale the interface** (`routeWatch` in `packages/relay/tailnet`). It asks the system by connecting a UDP socket, which sends nothing: before the node starts, whenever Tailscale sees the network change, and before every connection, since the route may come up after the last event.
- **Every Tailscale address goes through the app's own node first**, if that is signed in, and by the system 0.4 seconds later or when the node fails (`overTailnet`). Both prove the computer's key, so it does not matter who answers.
- **A daemon lets devices in at the Tailscale address of its computer** (`tailnetEntry`), at port 6767, while the daemon listens on the loopback interface. Pairing codes, the server info and the fleet name the address.
  - It is on by default, so that every computer on Tailscale is an entry without a step of its own. `tailnet_entry: false` turns it off, in `config.yaml` only: no connected client opens or closes a port. It was off by default in 0.2.2.102.
  - It serves `/relay/ws` and nothing else, to Tailscale peers only, and being on the tailnet is no credential: a peer needs an invitation or a paired device.
  - Only the daemon at the default port has one, because the app takes no other port on Tailscale.
  - The interface has to be Tailscale's by its name or its IPv6 prefix. Providers use 100.64.0.0/10 too.

## Alternatives considered

- **Turn off the binding of sockets** (`netns.SetDisableBindConnToInterface`): one line. The node sets it again from the network map, and Tailscale would still not open its sockets again after a change.
- **`NWPathMonitor`**: the way of Tailscale's own app. NSGo reports being online, not the interface, so it takes native code for an answer that the routing table gives.
- **Sign in the embedded node of every computer**: no new listener. It is one more sign-in for each computer that is on Tailscale already, and a computer that joins later is missing until somebody does it.
- **Listen on every address by default**: opens the whole daemon to every network the computer is in.
- **Off by default**: an update opens no port that nobody asked for. Every computer then needs the setting, and one that joins later is no entry until somebody remembers it. What the port takes is narrow enough to open it.
- **Open the entry only while a device is paired**: the first pairing code could not name the address.

## Consequences

- An update opens port 6767 on the Tailscale address of every computer whose daemon listens on the loopback interface at the default port. Others on the tailnet can reach it, and get no further without a credential.
- The access rules of the tailnet have to let the phone reach that port.
- A phone learns the new entries the next time it is connected to its paired computer.
- A paired computer that is asleep is still away. The phone enters by another one.

## Verification

`TestRouteWatchTellsOfANewInterface` covers when Tailscale is told, `TestPhoneTailnetReconnect` the way through the app's own node after the addresses are known, `TestDevicesEnterOverTheTailscaleOfTheComputer` what the entry serves, to whom and with which setting, and `TestTailscaleAddrsOf` which interface counts. No test has a cellular network: the change from Wi-Fi to cellular has to be tried on an iPhone, with and without the Tailscale app connected.
