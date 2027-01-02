# Agent Note: A host's card shows what fills the computer

Status: implemented

## Problem

The card of a computer in Settings > Hosts had three numbers: processor, memory and load. A computer that is slow because its disk is busy or its network is full looked idle, and the free space was one small word among the counts of sessions.

## Decision

The card on computers has four tiles of the same shape, as the health page of Spruce has them: processor, memory, disk and network, each with its number, the last minute, and two figures behind it. The load belongs to the processor and stands in its tile.

- **Wire**: `MachineStatus` gains `cpuSystemPercent`, `load5`, `load15`, `swapUsed`, `diskTraffic` and `networkTraffic`. All are optional. `Traffic` is bytes per second and not a counter, so a client needs no second answer and no clock of the other computer.
- **Who pays**: swap and traffic are read by `Monitor.MachineStatus`, which only clients that show a computer ask for. `Monitor.Load`, the placement's question every few seconds, and the pressure sampler do not read them.
- **First answer**: a rate needs an earlier reading. The first answer, or one after more than a minute, has none, and the request does not wait for it.
- **Interfaces**: only those of the hardware count, because bridges, tunnels and virtual switches carry the same bytes again. A container has only virtual ones, so all but loopback count there.
- **Older daemons**: a daemon that tells none of the new figures counts no network, and its card has three tiles. Figures it does not tell are left out.

On a phone the card of a computer keeps its three readings, and the computer's own page has the network as a fourth chart, received and sent together, with what the disks read and write under how full they are.

## Alternatives considered

- **Counters on the wire**: every client would keep the previous answer and divide by the time between two answers, and several clients would disagree after a pause.
- **gopsutil for the network on macOS**: it starts `netstat` for each reading. The kernel answers the same through `sysctl`.
- **A fixed scale for the network**: there is no speed that is full for a computer. The chart's top is the highest value of the minute and at least 64 KiB/s, so a quiet minute stays flat.

## Consequences

- A new figure of a computer has a place, the tile it belongs to.
- On Windows the traffic of a VPN's interface counts beside that of the network card, as gopsutil does not tell hardware from software there.

## Verification

`TestTrafficMeter`, `TestPreferredInterfaces` and `TestMachineStatusTellsTraffic` cover the daemon, `TestNodeReadingFollow` the history, and `TestKajiNodesDesktop` in `apps/ade` the card against real daemons, and `TestKajiMobileHostsTab` and `TestHostPageTraffic` in `apps/companion` the page on a phone.
