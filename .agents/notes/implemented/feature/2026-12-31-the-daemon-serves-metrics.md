# Agent Note: The daemon serves its numbers to Prometheus

Status: implemented

## Problem

Whoever runs several daemons could watch them only on Kaji's own pages. `/health` says that a daemon answers and nothing about its work, so no monitoring could tell that turns fail, that a queue grows or that a host is gone (#2240).

## Decision

`GET /metrics` answers in the text format of Prometheus, made by `prometheus/client_golang`, which the daemon's module graph already had.

- **Who may read it is who may read `/status`.** Both pass `Daemon.forPageReaders`: the password, the local credential, or a principal with `daemon.read`. A daemon without a password shows it without a token to its own computer only. It is also on `control_center.listen`, where every reader needs a token, so a Prometheus on another computer needs neither the daemon's port nor its password. The token of `kaji control link` can read the pages and the metrics, opens no socket and expires.
- **A label never holds a word that a user chose**: no project, path, prompt, title, person, host, address, server ID or model. The labels are fixed words, the HTTP status, and the ID of an agent. Agents that come with Kaji have their ID, and all others are `custom`, because the user named them. This keeps the number of series small too. A new metric must follow it, and `TestMetricsNameNothingOfTheUser` looks for such words.
- **State is read when somebody asks** (sessions, clients, links, queues), so nothing has to be kept in step. **Events are counted in memory** and start at zero with the daemon, as Prometheus expects of a counter; `rate` and `increase` handle the restart.
- **`session.Listener.OnTurnUse` tells each turn once**, from where its usage is recorded. `OnTurnSettled` tells a turn a second time when a compaction followed it. A turn cut by a closing daemon counts as `interrupted`, and a compaction adds tokens but no turn.

## Alternatives considered

- **A switch that is off by default**: the smallest surface. The endpoint shows less than `/status` to the same readers, so a switch protects nothing and is one more thing to find.
- **Totals from the database**: they would survive a restart. Records are pruned and removed with their session, so a counter would fall, which Prometheus reads as a restart.
- **OpenTelemetry with a push to a collector**: fits a daemon behind NAT. It needs an address, credentials and a queue in the configuration, and a collector can read this endpoint already.
- **The model as a label**: useful for cost. The names come from the user's configuration and gateways, and the usage page already has them.

## Consequences

- Prometheus, Grafana Agent and similar programs read a daemon with a bearer token and nothing else to set up.
- Aggregated token and session counts are open to every device with `daemon.read`, also one without `workspace.read`.
- Several custom agents cannot be told apart in the numbers.
- An answer copies the list of sessions, so it is meant for one question every few seconds and not for many a second.

## Verification

`metrics_test.go` in `packages/daemon/server` runs turns and reads their numbers, and gives a project, host, schedule, title and custom agent names that must not appear. `TestControlPagesAuth` asks `/metrics` with every kind of credential on both ports.
