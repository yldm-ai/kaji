# Agent Note: A pairing knows several addresses

Status: implemented

## Problem

A pairing code named one address. A phone paired at home lost its computer outside, one paired over Tailscale went the long way at home, and a router that gave the computer another address ended the pairing.

## Decision

- **A pairing code carries every address of the computer**: those of its networks, the local ones first and then those of Tailscale, and up to four the user enters, such as a name of their own or a proxy. Settings > Hosts > Other addresses for pairing and `kaji daemon config set addresses` take them.
- **They are used only over a connection that is encrypted to the computer's key**, which the code has as well. The daemon takes such connections on its own port at `/relay/ws`, as Kaji's Tailscale node did already. In another network somebody else may have the address `192.168.1.5`. Nobody without the key gets the credential, or learns more than that somebody tried.
- **The app tries them in turn.** The next one starts when one fails or takes longer than 0.4 seconds, the first connection wins, and the next time the one that worked goes first. An app that may not use the local network leaves out the addresses there.
- **The computer tells its paired apps its addresses with every connection**, so a changed address needs no new pairing, as long as one of the others still works. A pairing from before this change learns them the same way, and keeps its own address as the last resort.
- **A new pairing over the local network is encrypted.** The app takes the encrypted way to the address in the code. An older app or an older daemon goes on as before.
- **The hosts of the entered addresses pass the allowlist of `hostnames`**, as the user has said that they lead here. A loopback address is refused: on another device it means that device.

## Alternatives considered

- **A relay server**: it would reach a computer behind any router, but somebody has to run it, and it sees who talks to whom. That is the owner's decision.
- **Opening a port in the router (UPnP)**: it puts the daemon on the internet without the user asking for it.
- **Looking for the computer in the network with Bonjour**: it finds names, not whose they are, and works at home only, where the address is known.
- **Trying the addresses over the plain connection of the older pairing**: the credential would go to whoever has that address in the network one happens to be in.

## Consequences

- A QR code has a few more characters for each address. There are at most eight.
- The keychain entry of a pairing is bound to its first address and its key. The other addresses are not part of it, so they can change without losing the credential.
- The CLI's `--host` with a pairing link and the links between daemons still use the one address.
- `addresses` stays on its computer when its data moves to another one.

## Verification required

`TestSealedURL` covers what counts as an address, `TestRoadsTakeTheOneThatWorks` and `TestRoadsCloseTheSlowerConnection` the order and what happens to the slower connection, `TestPairingWithSeveralAddresses` the code, the allowlist, an older client and another computer at the first address, and `TestWaysToAPairedComputer` and `TestPairingOverTheSecondAddress` the app. A change of networks on a real phone has to be tried by hand.
