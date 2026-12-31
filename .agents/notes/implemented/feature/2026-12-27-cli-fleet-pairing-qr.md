# Agent Note: `kaji pair` leads a phone into the whole fleet

Status: implemented

## Problem

[Every computer opens the whole fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md), but the link of the command line did not always lead to one:

1. Most computers of a fleet listen on `127.0.0.1` and are linked over SSH. `kaji daemon pair` on such a computer printed a link to `ws://127.0.0.1:6767/ws`, which no phone can open, and said nothing about it.
2. A link with [several addresses](2026-12-27-pairing-with-several-addresses.md) made a QR code of 85 columns, which a terminal of 80 wraps, so that no camera reads it.
3. `kaji daemon invite` printed a link without a QR code, and there was no `kaji pair` beside `kaji start` and `kaji status`.

## Decision

`kaji pair` is `kaji daemon pair` (`apps/cli/internal/daemoncmd/pair.go`). Both, and `kaji onboard`, print a link that a phone can use when the fleet has a way for it.

- **Another computer issues the invitation when no other device reaches this one.** The command asks the daemon for its offer. When every address in it is a loopback one, it goes through the online hosts whose `EntryAddresses` other devices can dial, those on Tailscale first, and has one create the invitation over `hub.route.call.request`. The phone is then paired with that computer and reaches this one through it.
- **Only a computer that lists this one is asked.** With `private_hosts` on either side, or a host that is switched off there, the phone would end up on a computer that knows nothing of this one, and somebody would have given away rights on it for nothing.
- **The invitation gives what it gave before.** The preset is that of [owner pairing](2026-12-30-owner-pairing-and-cloud-remote-desktop.md): owner when the caller is one, else operator, and operator for `kaji onboard`. The other computer checks the request against the rights that the caller has here, since these travel along. The link works once and for 15 minutes. The output says where it leads, what it allows, and until when.
- **`kaji daemon invite` stays with this daemon.** It belongs to `kaji daemon invitations`, which lists and revokes by ID what this daemon issued, and an invitation of another computer would not be among them. It has the QR code and the warning.
- **A link that no phone can reach is still printed, with a warning** and the three commands that change it. In JSON it is `reachable: false`.
- **The QR code has low error correction** (`cmdutil.TerminalQR`). A link of up to 425 characters then fits 80 columns.

## Alternatives considered

- **Put all computers of the fleet into one code**: no computer has to be chosen. The code grows with the fleet until no camera reads it, and [the fleet](../architecture/2026-12-27-the-fleet-outlives-its-entry.md) tells a paired phone about the other entries anyway.
- **Let the daemon pass the invitation on**: the dialog of the app would profit too. An invitation of the daemon would then sometimes be one that it neither lists nor revokes, and every client from before would show it as its own.
- **Refuse to pair on a loopback address**: nobody would scan a useless code. A forwarded port and a second client on the same computer use such a link, and `kaji onboard` runs before the address has been changed.
- **Ask every online host for its offer**: finds one whose addresses the fleet has not heard of yet. In a large fleet over SSH most listen for themselves only, and each would cost a round trip before the link appears.
- **Leave out the quiet zone around the code**: saves eight columns. Cameras need it on a dark terminal. A code on a screen is not damaged, which is what more error correction is for.

## Consequences

- The invitation of another computer is listed and revoked there (`kaji --host <computer> daemon invitations`). It ends by itself after 15 minutes.
- `serverId` and `hostname` in the offer of `kaji daemon pair --json` can be those of another computer of the fleet.
- With `--anytls` nothing is handed on, because the AnyTLS server stands before this computer.
- A computer that only listens on the local network counts as reachable, although a phone elsewhere does not reach it.
- A link with more addresses than fit into 425 characters still wraps in a terminal of 80 columns.
- The pairing dialog of the app does not hand on.

## Verification

- `apps/cli/pair_test.go`: `TestPairLeadsThePhoneIntoTheFleet` pairs on a computer that listens only for itself, enters the other one with the link, reaches the first through it, tries the link a second time, and pairs again after the other one has switched the first off. `TestPairSaysWhenNoPhoneReachesTheLink` compares the warning, the access and the width of the QR code with and without an address, for `pair`, `daemon invite` and `onboard`.
- `apps/cli/internal/daemoncmd/pair_test.go` covers which addresses and hosts count. `TestTerminalQRFitsStandardTerminal` in `apps/cli/internal/cmdutil` has a link with two addresses.
- Not tried with a phone's camera.
