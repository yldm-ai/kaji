# Agent Note: The daemon keeps its memory

Status: implemented

## Problem

A Windows computer whose daemon runs in WSL2 was offline three times on 2027-01-02, for up to 17 minutes each. Nothing had restarted, and the computer did not sleep.

- A test that was sent there over SSH, by no agent of Kaji, took 12 to 13 GB of the 16 GB. The kernel took the pages of all other programs, also the code of the daemon, and read them again and again: for 97% of the time everything waited for memory. Only when nothing was left did it end the test, three times out of three.
- All limits of Kaji are for its agents: [their slice](../architecture/2026-12-27-agents-have-a-slice-of-their-own.md), [its memory](2026-12-30-agents-stay-within-the-users-memory.md) and [its CPU](2026-12-29-a-busy-computer-stays-online.md). Nothing kept memory for the daemon.
- The other computers with Linux had the same gap, and two more. The systemd of a user gives its services an `oom_score_adj` of 200, so a daemon of 300 MB on a computer with 23 GB ends before a build of somebody else that holds 4 GB. And units from before `OOMPolicy=continue` are never written again: there systemd stops the daemon when the kernel ends one program in its service, such as a build in a terminal, and starts it 30 seconds later.

The user decided that no computer may be lost, before everything else that runs on it.

## Decision

- **The daemon reserves memory when it starts** (`KeepOnline` in `packages/daemon/system/service/keep_linux.go`): `MemoryMin` of an eighth of the memory, at most 1 GB, for its service and every slice above it that the same systemd owns. It is set until the next start of the computer, so a node has it with its next update, and a value of an administrator stays. Only the main process of a service does this, not a daemon in a terminal.
- **Root has to do the rest for a daemon of a user**, because the kernel counts a reserve only as far as everything above has one. `kaji daemon service install` prints the command, and the log has it at each start while the reserve is missing. A node in a cloud has it from cloud-init.
- **The daemon takes back its `oom_score_adj`**, as far as the kernel lets it, and its agents have 200. The kernel then ends their programs first.
- **An older unit gets `OOMPolicy=continue`** when the daemon starts, as [an older launchd definition gets its process type](2026-12-29-a-busy-computer-stays-online.md).
- **The agents have a limit on every computer with Linux**, seven eighths of its memory. Before, only WSL and computers with a limit had one, on the ground that the kernel ends one program and the computer goes on. It does, but after minutes without an answer.
- **The connection to systemd is a package of its own**, `packages/daemon/internal/systemd`, as agents and service both need it.

## Alternatives considered

- **Limit everything that runs beside Kaji**: it would have stopped this test early. The programs are not Kaji's, and a fixed limit wastes memory on a computer that others use. On the computer of the report its owner has one now, set by hand.
- **`sudo -n` from the daemon**: no command to run by hand. On a computer without such a right, each try is a failed login that the administrator gets mail about.
- **`mlock` in the daemon**: needs no systemd, but a user may lock only 8 MB.
- **A higher `CPUWeight` for the daemon**: the terminals in its service would get it too, and the CPU was not what was missing.
- **systemd-oomd**: it ends programs before the computer hangs, but servers with Debian and WSL have none, and it ends a whole agent in place of one build.

## Consequences

- Up to 1 GB is not there for other programs while the daemon uses it.
- A daemon of a user is only protected after somebody ran the command as root.
- macOS and Windows have no such reserve. There the daemon has its priority only.
- A Mac with FileVault is offline after a restart until somebody logs in.

## Verification

- `TestKeepMemoryOfARealService` reserves memory for a service of a real systemd, as a user and as root, and leaves the value of an administrator. `TestTheKernelEndsAgentsBeforeTheDaemon` reads the score of a real process. The others cover the command for root, the older unit and the units above the daemon.
- On the computer of the report, with the same reserve and a limit of 10 GB for logins set by hand: while builds held 10 GB and ran into that limit over 200,000 times, the daemon answered 30 of 30 requests within 4 ms.
- Not run: a new node in a cloud, and the same test that took the computer offline.
