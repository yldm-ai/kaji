# Load balancer placement audit

The audit covers automatic placement in `packages/daemon/server/placement.go` and `packages/daemon/fleet/placement`. The evidence below comes from the code paths and regression tests in this repository.

## Defects

### LB-1: a measured idle CPU was rejected by a stale load average

**Status:** fixed in this change.

`loadReading` uses `CPUBusyPercent` when the host provides it and falls back to `Load1` only when the CPU reading is unavailable. `Gauge.loadLocked` nevertheless used `HostLoad.Load1` for the free-slot decision on every reading. A host reporting 3% CPU and a load average of 40 on 8 cores was therefore marked `no_slot`, even though its measured CPU had room for work. The regression was reproduced by `TestLoadAverageIsNotTheCPU` and the gauge-level case in `TestGaugeRefusesAtEveryCap`.

The fix records when the CPU value came from the load-average fallback. The load average can still close a host when CPU telemetry is missing; a measured CPU value now takes precedence when the host is idle.

## Checks of adjacent placement paths

These paths were reviewed and have regression coverage in the current tree:

- Host labels, taints and tolerations are matched in `Placer.Order` and rechecked by `reserve` before a reservation is issued (`TestPlacerFollowsHostRules`, `TestPlacementFollowsLabelsAndTaints`).
- Offline, busy, stale and unsupported hosts are excluded with explicit reasons (`TestPlacerSkipsHostsItCannotJudge`, `TestABusyHostDoesNotAnswer`).
- Reservations reduce free slots atomically and expire when abandoned (`TestReservationsHoldTheirRoom`).
- Work waits while a matching host is CPU-bound or has no slot, then retries when capacity returns (`TestPlacementQueuesUntilTheCPUIsFree`, `TestPlacementQueuesWhileNoHostHasAFreeSlot`).
- Repository, provider, tool and kubeconfig requirements are checked by the destination before placement (`TestPlacementKeepsWorkHereThatOthersCannotDo` and the placement capability cases).

No additional confirmed defect was found in these adjacent paths during this audit.

