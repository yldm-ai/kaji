# Agent Note: Setup over SSH keeps the address of the daemon

Status: implemented

## Problem

The script that sets up and updates a host over SSH started every daemon with `--listen 127.0.0.1:<port>`. A daemon that listened on every address, by a flag or by `listen_addr` in `config.yaml`, was only reachable from its own computer after an update, which the app also does by itself. For a service the address went into its definition, where it overrides `config.yaml` for good.

## Decision

- **The probe reads two addresses**: the one of the running daemon from `kaji daemon status`, and `listen_addr` from `kaji daemon config get`. `planListen` in `packages/sshtunnel/bootstrap.go` decides from them, and the script only gets the result. Its way back to the version before uses the same one.
- **An update never widens who can reach the daemon.** The address of the daemon that ran is kept, also when `config.yaml` names a wider one. A stopped daemon gets the address of `config.yaml`. A first setup, and a daemon that does not say where it listens, get loopback.
- **An address that `config.yaml` has as well is not given again**, so a service has no copy of it in its definition and a later change of the config counts.
- **The tunnel ends at 127.0.0.1**, with the port of the host entry. Loopback and every address serve it at that port. Any other address does not: setup then moves the daemon to loopback, as before, and says so. An update that the app does by itself leaves such a host alone, because something else on it leads the tunnel to the daemon. A daemon that is up to date is not touched, and the error names its address.

## Alternatives considered

- **Leave `--listen` out of every update**: a daemon that ran on loopback by a flag would open up when `config.yaml` names every address.
- **Keep the address of one interface and connect the tunnel there**: the host entry would need an address on the host beside the port, for a case that nobody reported.
- **Read the address in the script**: it would have to parse JSON with the tools of an unknown host.

## Consequences

- `--web-ui` and `--web-ui-dir` are still lost in an update over SSH, because `kaji daemon start` and `kaji daemon service install` do not take them. `web_ui.enabled` in `config.yaml` stays.
- A definition that an earlier update wrote with loopback keeps it: the daemon runs there, and nothing tells that it was meant differently.

## Verification

- `TestPlanInstallKeepsTheAddress` and `TestBootstrapKeepsTheAddress` in `packages/sshtunnel`. The second one runs the script against a stand-in for `kaji`.
