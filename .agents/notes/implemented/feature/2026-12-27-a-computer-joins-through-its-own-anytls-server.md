# Agent Note: A computer joins through an AnyTLS server of its own

Status: implemented

## Problem

A computer at home, such as a Proxmox host, has to join the connected hosts from networks where neither SSH nor Tailscale reaches it. Kaji can dial a daemon through an AnyTLS server, but the repository only said that such a server may exist, not how to set one up safely. A plain sing-box configuration forwards to any address its host can reach. On the computer of the daemon that includes the loopback interface, where a daemon without a password takes every client for its owner (see [who a daemon takes for its owner](../architecture/2026-12-26-who-a-daemon-takes-for-its-owner.md)). The AnyTLS password alone then gives full control, which a trial with sing-box 1.14.11 confirmed.

## Decision

`deploy/anytls` holds a generator, a smoke test and a runbook, which `docs/install.md` links. It is named after the way in, since it fits any computer behind a router. Nothing in Kaji itself changes.

- **sing-box runs beside the daemon** and passes TCP to one address and port. Every other destination is rejected.
- **The daemon listens on its LAN address.** `render.sh` refuses loopback and wildcard addresses, and names, which the rule on `ip_cidr` would never match.
- **The certificate is self-signed and pinned** by the fingerprint in the link.
- **Joining uses a pairing link**, made with `kaji daemon pair --anytls -`. The AnyTLS password only opens the way.
- **`smoke.sh` checks the refusals**, not only that the way is open, and runs with an empty home so that no saved credential lets it in.
- **Real addresses and secrets stay out of the repository.** `render.sh` never replaces files, because a new password cuts off everybody who has the old link.

## Alternatives considered

- **SSH**: no new service, and the host is shared with the whole fleet. It stays the first choice where it works, and the runbook says so.
- **Forward to `127.0.0.1` and set a daemon password**: the daemon is then closed to the LAN. Safety would rest on a setting made elsewhere, and forgetting it fails open.
- **A certificate from a public authority**: no fingerprint to carry. It needs a domain and renewal, and a pinned certificate already excludes everybody else.

## Consequences

- One open port leads to Kaji only, and a leaked AnyTLS password does not open the daemon.
- The stretch from sing-box to the daemon is plain WebSocket, but stays within that computer.
- An AnyTLS host is not shared with the fleet, so each computer that needs it is paired by itself.
- The daemon also answers on the LAN, where it asks for pairing.
- sing-box is updated by hand.

## Verification

`deploy/anytls/render_test.sh` runs in CI and covers the rule, the refused addresses, file permissions and existing files. With `KAJI_SING_BOX` set, sing-box checks the configuration too. The whole way was tried with sing-box 1.14.11 and two Kaji daemons on one Linux computer, not on a Proxmox host.
