# Agent Note: Work with full access skips the hosts that refuse it

Status: implemented

## Problem

Claude Code refuses to skip permissions as root. On a host whose daemon runs as root, such as `pc-win11`, every session with full access failed a second after its start. Placement did not know that: the host said that the provider was ready. Since nothing ever ran there it stayed the least loaded one, so it drew more work than any other and failed it. In an acceptance run on 2026-12-31, 15 of 15 such Claude sessions that were placed there failed, while a new cloud node was on its way for the same work.

## Decision

- **The request for a reservation says whether the session starts with full access** (`HostReserveRequest.FullAccess`), and a host whose agent would refuse that answers `no_full_access` (`PlacementNoFullAccess`). The host decides, because only it knows its user and the environment of its providers.
- **The refusal lasts for the piece of work**, as a missing tool does, and counts as the state of that one host: a cloud node runs as a user of its own, so it does not keep the pool from growing.
- **`IS_SANDBOX` is respected**, both in the provider's configuration on the host and in the environment of the session, as the error of a refused start tells users to set it.

## Alternatives considered

- **Set `IS_SANDBOX` for root**: the work would run there. Only the user knows whether the machine is disposable, which is why Kaji does not set it.
- **Start the session in a mode that asks**: nobody may be there to answer, and the user chose another mode.
- **Leave out a host where sessions failed lately**: it covers other causes too, but one bad prompt or an outage of a provider would close good hosts.

## Consequences

- Hosts from before this ignore the field and take the work as they did, so a host needs the update itself. A control computer from before does not send it.
- When every host refuses, the work fails at once with the reason, unless the pool can make a node.
- A session without a mode of its own is not covered: the default there already is no full access when Claude Code would refuse it.

## Verification

- `TestRefusesFullAccess` covers Claude, its profiles, other agents and `IS_SANDBOX` in the provider's configuration.
- `TestPlacementPassesOverAHostThatRefusesFullAccess` places work on two hosts that refuse, with full access, in a sandbox and without full access.
