# Agent Note: Hub-global project and test-device locks

Status: implemented

## Problem

Session locks in `packages/daemon/agents/session/locks` were strictly host-local: repository locks were keyed by the local checkout path (`repo:<mainRoot>`), claims carried only a `sessionId` with no `serverId`, test devices had no canonical host-scoped lock key, explicit lease TTLs could not be requested or renewed, and worker daemons never coordinated lock operations with the fleet control computer. Two sessions on different hosts pushing to the same Git remote or running instrumentation tests against the same device could acquire conflicting local locks.

## Decision

The fleet control computer acts as the single lock coordinator for every connected host, extending the role described in [one control computer](../architecture/2026-12-27-one-control-computer.md):

- **Canonical keys**:
  - Project locks resolve the Git remote URL (via `gitremote.Parse`, folding `github.com` path case to match `gitremote.Same`) into `project:<host>/<path>` so clones and worktrees on different hosts share one global lock. Repositories without a remote fall back to a per-host path key (`repo:<root>` locally, `repo:<serverID>:<root>` from a remote worker).
  - Test-device locks use `device:<host>:<device>` (via `device` / `deviceHost` fields or a `device:` prefix on `resource`), resolving host names to their server ID so the same physical or emulated device is serialized across the fleet without colliding with identically named devices on other hosts.
  - Free-form shared resource locks keep `resource:<name>`.
- **Multi-host claims and fail-closed forwarding**: Claims are keyed by `(serverID, sessionID)` and carry `serverName` and optional `expiresAt`. Worker daemons enrich requests locally (session title, cwd, canonical remote URL, resolved device host) and forward `list`, `acquire`, `release`, and `renew` to `d.controlLink()`. If the control computer is unreachable, workers fail closed instead of granting conflicting local locks. So does a computer that another one takes for the control computer while it is not: it grants nothing over a host link.
- **Cross-host wakeups and cleanup**: The control computer delivers `lock-granted` and `lock-lost` notices back to remote holders via `session.lock.notify.request`, and probes remote session liveness over the host link during sweeps (without evicting on transient link errors). A session whose host is out of reach when the lock becomes its own keeps it, and is told by a later sweep. So is one that lost its lock meanwhile, unless it holds the lock again by then. That message waits in memory only, so a restart of the control computer forgets it. A host that is no longer in the fleet counts as gone, so its claims go. The control computer drops remote claims immediately when workers report archived/closed/deleted sessions via `session.lock.drop.request`.
- **A restart asks no other computer about its sessions**: the saved locks are restored once the host links exist and before any computer connects. Only claims of the computer's own sessions are checked then; those of other computers stay until a sweep gets an answer. Restoring them earlier ended the daemon at its start as soon as a session of another computer held a lock, and asking before the computers are connected could take a session for gone.
- **Lease TTL and renewal**: Callers may request an optional `ttlSeconds` lease (bounded by `Deps.MaxLeaseTTL`, default 24h) and extend it via `session.lock.renew.request` (`renew_lock` MCP tool, `kaji lock renew` CLI). Expired leases evict even when no session is queued. A renewal without a TTL keeps the length of the lease, and gives none to a lock without one.
- **MCP routing**: `mcp.ExtendedDeps.Locks` uses a `LockService` interface backed by `Daemon` so MCP calls on worker daemons also route through the hub control computer.

## Alternatives considered

1. **Keep locks host-local and rely on user discipline across hosts**: Rejected because multi-host fleets routinely run parallel sessions against the same repository remote or remote test devices; local-only locks silently permit concurrent merges or device test runs.
2. **Distributed consensus (Raft / gossip) across all daemons**: Rejected because Kaji's fleet already designates one control computer ([one control computer](../architecture/2026-12-27-one-control-computer.md)), and routing locks through it reuses existing authenticated host links and SQLite persistence without adding cluster quorum complexity.
3. **Fail open to local locks when the control computer is unreachable**: Rejected because granting a local lock during a partition defeats mutual exclusion for global projects and shared devices; explicit operator promotion (`kaji control promote`) already handles control computer failover.

## Consequences

- **Benefits**: Sessions across all hosts in a fleet serialize merges/releases on the same repository remote and exclusive access to shared test devices, receive cross-host lock wakeup messages without polling, and can bound long holds with renewable TTL leases. Single-host daemons behave identically to before and preserve persisted lock keys.
- **Costs**: Lock operations on worker hosts incur one round-trip to the control computer and fail while the control computer is unreachable. If the control computer is replaced by promoting another host, in-flight locks stored on the previous control computer's SQLite database are not replicated automatically.

## Verification

- `packages/daemon/agents/session/locks`: unit tests cover canonical cross-host project URLs, distinct `(serverID, sessionID)` claims with identical session IDs, host-scoped device locks, `Renew`, and TTL lease expiry with queued and empty queues.
- `packages/daemon/server`: `TestHubGlobalProjectAndDeviceLocksAcrossHosts` exercises a 3-daemon fleet (control + two workers) covering cross-host project contention, lease renewal, cross-host `lock_granted` delivery, host-scoped device locks, automatic drop on worker session archive, and fail-closed behavior when the control computer goes offline.
- `TestLocksOfOtherComputersOutliveARestart` starts a daemon whose saved locks are held, granted and awaited by sessions of another computer.
- `packages/daemon/agents/mcp` and `packages/daemon/server`: `TestLockTools`, `TestSessionLocksAcrossWorktreesAndRestart`, and `TestReadOnlyRequestsCheckTheirPaths` verify MCP tool wiring, restart recovery, and read-path permissions.
