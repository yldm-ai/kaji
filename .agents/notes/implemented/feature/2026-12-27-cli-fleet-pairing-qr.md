# Agent Note: Terminal QR codes in CLI pairing open the whole fleet

Status: implemented

## Problem

Pairing a phone from the command line had three gaps relative to the fleet architecture in [every computer opens the fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md) and [the fleet outlives its entry](../architecture/2026-12-27-the-fleet-outlives-its-entry.md):

1. `kaji pair` did not exist as a top-level command; only `kaji daemon pair` and `kaji onboard` printed a terminal QR code, while `kaji daemon invite` printed only a raw link.
2. Daemons in a fleet often listen on `127.0.0.1:6767` and link over SSH, leaving only one or a few computers directly reachable from phones (over Tailscale, LAN, or configured `addresses`). Running `kaji daemon pair` or `kaji onboard` on a loopback-only fleet member blindly minted an invitation pointing at `ws://127.0.0.1:6767/ws`, which a phone could not reach, and gave no hint that a phone scans one entry to connect to the whole fleet.
3. Multi-address pairing links from [pairing with several addresses](2026-12-27-pairing-with-several-addresses.md) frequently exceed 331 bytes. At `qrcode.Medium` error correction, `TerminalQR` crossed 80 columns and wrapped in standard terminals, making the printed code unscannable.

## Decision

The CLI exposes `kaji pair` as a root alias of `kaji daemon pair` alongside `start`, `status`, `restart`, and `reload`, and routes `kaji pair`, `kaji daemon pair`, `kaji onboard`, and `kaji daemon invite` through a single fleet-aware pairing flow (`daemoncmd.CreateFleetPairing` and `daemoncmd.PrintFleetPairing`).

- **Whole-fleet pairing through a reachable entry**: Before minting an invitation, the CLI inspects the connected daemon's current pairing offer (`daemon.get_pairing_offer.request`) and its fleet hosts (`hub.list_hosts.request`). When the connected daemon only listens on loopback, `--anytls` is not set, and `private_hosts` is off, the CLI ranks online fleet peers (preferring the control computer with advertised `EntryAddresses` and `EntryKey`, then Tailscale entries, then other advertised entries, then remaining online peers), probes each candidate's pairing offer over `hub.route.call`, and issues the single-use invitation (`access.invitation.create.request`) on the first reachable fleet entry.
- **Fleet credential propagation**: Because every daemon is a fleet entry and propagates redeemed `kji_dev_` device credentials across the fleet, scanning the terminal QR code connects the phone to all computers in the fleet—including the loopback-only host where the CLI command ran—and syncs backup fleet entries for automatic failover.
- **Actionable feedback when standalone and loopback-only**: When no reachable fleet entry exists and the local daemon only listens on loopback, the CLI still prints the QR code and link (preserving local workflows and restart-warning behavior in `onboard`) and warns that a phone cannot reach loopback directly, listing the commands to expose LAN, Tailscale, configured `addresses`, or AnyTLS.
- **Terminal QR fit**: `cmdutil.TerminalQR` uses `qrcode.Low` error correction so multi-address pairing links up to 425 bytes stay within 80 columns on standard terminals without wrapping.

## Fleet entry selection and QR rendering

- `OfferReachable` treats an offer as phone-reachable when `TailnetURL` is non-empty, `Addresses` contains at least one non-loopback `SealedURL`, or `DirectURL` is an `anytls://` URI or non-loopback, non-unspecified URL.
- Candidate probing runs `daemon.get_pairing_offer.request` before `access.invitation.create.request` so loopback-only peers never accumulate unused pending invitations.
- `kaji pair` and `kaji onboard` preserve existing JSON keys (`offer`, `url` on `pair`; `config`, `daemon`, `pairingUrl`, `restartRequiredPaths` on `onboard`) and `kaji daemon invite` preserves `protocol.CreateInvitationResponse` in JSON output.
- `kaji onboard` normalizes wildcard listen addresses (`0.0.0.0:port`, `[::]:port`) to loopback (`127.0.0.1:port`, `[::1]:port`) when dialing the newly started local daemon.

## Alternatives considered

- **Pack all fleet hosts and credentials into one QR code**: Rejected for the same reasons recorded in [the fleet outlives its entry](../architecture/2026-12-27-the-fleet-outlives-its-entry.md): a QR code stays small and scannable when it carries one entry's offer and single-use token, while the fleet distributes the redeemed device credential and backup entries after connection.
- **Refuse pairing on loopback-only daemons**: Rejected because `kaji onboard` is also used during local setup and port-forwarding, and failing outright would break existing callers when a daemon is waiting for a restart after `--listen` changed. Printing the code with an explicit loopback warning keeps the command predictable while guiding users to a phone-reachable configuration.
- **Keep `qrcode.Medium` and shrink or remove the quiet zone**: Rejected because mobile QR scanners depend on a quiet zone around the symbol; dropping error correction from `Medium` (15%) to `Low` (7%) keeps the full quiet zone while fitting realistic multi-address fleet offers inside 80 terminal columns.

## Consequences

- **Benefits**: Running `kaji pair` or `kaji onboard` on any computer in a fleet—including a headless loopback-only worker—prints a scannable terminal QR code that connects a phone to the whole fleet. `kaji daemon invite` also prints a terminal QR code in human output, and `-q` outputs the raw pairing link for scripts.
- **Costs**: `CreateFleetPairing` performs lightweight read RPCs (`GetPairingOffer`, `ListHubHosts`, `GetDaemonConfig`, and `PlacementStatus` when hosts exist) before minting an invitation, and may issue up to two routed RPCs per candidate when delegating from a loopback-only fleet member. Lowering terminal QR error correction from 15% to 7% slightly reduces damage tolerance in exchange for preventing line-wrap corruption on 80-column terminals.
