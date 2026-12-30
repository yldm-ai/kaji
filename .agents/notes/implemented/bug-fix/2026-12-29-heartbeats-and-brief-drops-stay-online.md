# Agent Note: Heartbeats and brief drops stay online

Status: implemented

## Problem

Online computers, notably macOS hosts reached over SSH or LAN/Tailscale, were reported as offline or "daemon not responding" even while their daemons were running. Eight failure modes combined across the client heartbeat, daemon WebSocket writer, SSH tunnel dialer, and hub link/fleet status propagation:

- **Pong starvation and queue-full disconnects**: the daemon's `serveTransport` queued heartbeat `pong` frames at the tail of `sendCh` (depth 256). Under heavy outbound traffic (terminal output, sync, session bursts) a pong waited behind up to 255 frames and triggered client `ErrSilent`, or tripped `"outbound queue full"` and closed the socket.
- **Strict ping timestamp matching and clock steps**: `liveness.answered` required exact equality `timestamp == l.ping`, so a newer pong (for example from `Probe` or a subsequent ping) did not clear an earlier unanswered ping. `time.Now().UnixMilli()` could also collide or step backward across NTP adjustments or wake, and `pingLoop` did not refresh `l.since` after `writeLocked` finished, letting local write-queue wait eat into `silenceLimit`.
- **macOS sleep clock skew in `watchSilence`**: `watchSilence` checked only `time.Since(wait) > 2*every` (monotonic time). On macOS, the monotonic clock pauses during sleep while wall clock jumps, so a waking connection was dropped as silent instead of refreshing its grace.
- **SSH `ConnectTimeout` silently capped at 10 seconds**: `sshtunnel.connectSeconds` clamped every caller deadline to `maxConnectSeconds = 10`, nullifying `hub`'s 30-second `busyConnectTimeout` for `ssh://` hosts.
- **Tight TCP probe budget and missing timeout classifications**: `takesConnections` shared a single 2-second timeout between `ssh -G` host resolution and the TCP dial, and `ranOutOfTime` missed `os.ErrDeadlineExceeded`, `net.Error` timeouts, and SSH `"banner exchange"` / `"kex_exchange_identification"` failures.
- **Immediate offline flash on transient drops**: a standing link that lost its socket for any non-timeout reason immediately called `l.lost`, flashed `LinkOffline`, and slept 1 second before redialing, even when the remote daemon was up and would accept a reconnect immediately.
- **Fleet sync amplified busy and reconnecting hosts into offline storms**: `Fleet.readMembers` used `Links.online()` (strictly `LinkOnline` with non-empty version), broadcasting `LinkBusy` and briefly reconnecting hosts as `Online: false`. Peers reacted by marking the host offline and dialing it directly.
- **Direct `/health` probes bypassed `LinkBusy`**: `Manager.probeOneHost` stamped any failed `/health` request as `"offline"`, overwriting `LinkBusy` even when the request timed out while the host still accepted TCP connections.

Related decisions: [Connections are checked after a wake](2026-12-26-connections-are-checked-after-a-wake.md), [A busy computer stays online](2026-12-29-a-busy-computer-stays-online.md), and [A lost connection is not offline yet](2026-12-29-a-lost-connection-is-not-offline-yet.md).

## Decision

- **Priority pong lane on the daemon (`packages/daemon/server/server.go`)**: each `wsClient` has a 1-slot `pongCh` serviced before `sendCh` in `serveTransport`. `enqueuePong` replaces any unsent pong without touching `sendCh` or triggering `"outbound queue full"`.
- **Monotonic ping timestamps and forgiving periodic pong matching (`packages/client/liveness.go`, `packages/client/client.go`)**: `liveness.nextTimestamp()` issues strictly increasing non-zero timestamps across same-millisecond calls and backward wall-clock steps. `pingLoop` calls `live.pingSent(timestamp)` after `writeLocked` returns so local write queuing does not consume `silenceLimit`. `answered(timestamp)` clears `l.ping` for any `timestamp == 0 || timestamp >= l.ping`, while `Probe` continues to require `timestamp >= l.probe`.
- **Monotonic + wall-clock wake detection (`packages/client/liveness.go`)**: `watchSilence` calls `live.heard()` when either monotonic elapsed time exceeds `2*every` or wall-clock delta (`now.Round(0).Sub(wait.Round(0))`) exceeds `2*every` or steps backward past `-every`.
- **SSH connect timeout honors caller deadlines (`packages/sshtunnel/sshtunnel.go`, `packages/sshtunnel/proxy.go`)**: `defaultConnectSeconds = 10` remains the default for `Target.Args()` and contexts without a deadline, while `connectSeconds(ctx)` permits up to `maxConnectSeconds = 60` so `busyConnectTimeout` (30s) reaches `ssh -o ConnectTimeout=...`.
- **Separate resolve and TCP reachability budgets, broader timeout detection (`packages/daemon/fleet/hub/busy.go`)**: `takesConnections` gives `dialAddress` (`ssh -G`) 3 seconds (`resolveTimeout`) and TCP `DialContext` 5 seconds (`reachTimeout`). `ranOutOfTime` also matches `os.ErrDeadlineExceeded`, `net.Error` timeouts, and SSH `ErrUnreachable` details containing `"banner exchange"` or `"kex_exchange_identification"`.
- **One immediate reconnect before marking a standing link offline (`packages/daemon/fleet/hub/links.go`, `packages/daemon/server/placement.go`, `packages/daemon/server/control_center.go`)**: when a previously online standing link drops for a non-timeout reason, it enters `LinkConnecting` with `reconnecting = true` (after a 250ms `linkFlapPause` if uptime was under 5s) and redials immediately. Only if the reconnect fails does `l.lost` transition it to `LinkBusy` or `LinkOffline`. `placementSource` treats `Reconnecting` like `Busy`, and `controlCenter.reportOffline` waits another grace tick while `Reconnecting` is true.
- **Fleet sync preserves busy and reconnecting hosts (`packages/daemon/fleet/hub/links.go`, `packages/daemon/fleet/hub/fleet.go`)**: `Fleet.readMembers` reads `Links.reportedOnline()` (covering `LinkOnline`, `LinkBusy`, and `reconnecting`) and checks map membership rather than non-empty version strings.
- **Health probes respect `LinkBusy` (`packages/daemon/fleet/hub/manager.go`)**: when `probeOneHost` gets a timeout error while `takesConnections` succeeds, it records `LinkBusy` with `busyMessage` instead of `LinkOffline`.

## Alternatives considered

- **Raise `silenceLimit` or disable ping timeouts globally**: would mask real dead sockets for longer and delay recovery when a machine genuinely powers off or loses its network. Prioritizing pongs and fixing timestamp/wake accounting eliminates false `ErrSilent` drops without weakening dead-peer detection.
- **Increase `sendCh` buffer size instead of adding `pongCh`**: a larger queue still lets large bursts delay pongs behind hundreds of frames and still risks queue-full disconnects on slow links. A dedicated 1-slot priority channel bounds memory to one frame and guarantees heartbeats jump the backlog.
- **Pass `-o ControlMaster=no` in `sshtunnel`**: would break user `~/.ssh/config` setups that rely on shared SSH sessions for 2FA and bastions, as already documented in `packages/sshtunnel/sshtunnel.go`.
- **Treat every dropped standing link as `LinkBusy` unconditionally**: would misclassify a daemon crash or closed port as busy for up to 5 minutes. Doing one immediate reconnect attempt keeps `LinkOffline` immediate for dead daemons (the redial fails with connection refused) while hiding single transient socket drops.

## Consequences

- **Benefits**: busy daemons and waking macOS hosts keep their links alive across heavy output, clock adjustments, sleep/wake cycles, and single transient SSH/socket drops; fleet peers no longer storm a busy host with redundant dials; SSH hosts actually receive the 30-second `busyConnectTimeout`.
- **Costs**: a standing link that drops due to a sudden remote shutdown takes one immediate redial attempt (a fast refusal on live hosts, or up to `linkConnectTimeout` if packets are blackholed) before entering `LinkOffline`. During `watchSilence` wall-clock jumps (such as manual NTP adjustments), silence detection grants one extra `silenceLimit` window.
- **Unchanged boundaries**: `Target.Args()` still defaults to `ConnectTimeout=10`; `Probe` still rejects stale or zero-timestamp pongs; `LinkManager` still clears `l.cli` immediately on disconnect so control-center lost-host detection remains responsive when a link truly stays down.

## Verification

- `packages/client`: `TestNextTimestampMonotonicAcrossClockSteps`, `TestAnsweredClearsPingOnNewerOrZeroPong`, `TestPingSentRefreshesSilenceAfterWriteQueueDelay`, plus existing `TestSilentDaemonDisconnects`, `TestProbe*`, `TestAPongAnswersThePingBeforeIt`, `TestLargeFrameOnSlowLinkStaysConnected`, and `GOOS=js GOARCH=wasm go build ./packages/client/...`.
- `packages/sshtunnel`: `TestConnectSecondsHonorsContextDeadline` alongside `TestArgsMatchPaseoSSHTransport` and full package suite.
- `packages/daemon/fleet/hub`: `TestSSHThatIsNotGreetedRanOutOfTime`, `TestTransientDropReconnectsWithoutFlashingOffline`, `TestReportedOnlineIncludesBusyAndReconnecting`, `TestProbeMarksTimedOutReachableHostBusy`, and full package suite.
- `packages/daemon/server`: `TestEnqueuePongDoesNotDisconnectFullQueueAndKeepsLatest`, `TestServeTransportWritesPongAheadOfQueuedFrames`, `TestABusyHostIsNotReportedOffline`, `TestControlCenterMergesDaemons`, `TestHostLostDuringADigestIsOfflineEverywhere`, `TestSilentHostHoldsUpADigestOnce`, and `TestFleet*`.
