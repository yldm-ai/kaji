# Agent Note: An installation of tools that hangs replaces the machine

Status: implemented

## Problem

On 2026-12-31 the promotion of canary 0.2.4.120 failed: its cloud host in `asia-northeast1-a` was still installing its tools after 30 minutes. Other attempts at Google Cloud met a zone without machines, and quotas of 32 cores and 500 GB of SSD. The image build of the day before installed the same tools on the same kind of machine in less than 4 minutes, so this one hung. The code let it, and hid where:

- `ssh` ran without keepalives, so a connection that broke off silently was waited for until the limit of 20 minutes.
- That limit began again with each restart of the daemon, and what the script had printed was dropped when the limit ended it.
- `curl` accepted 1000 bytes per second without an end, and `apt` waited 10 minutes for a lock.
- A failure after the start led to no other zone and to no other provider.
- A full zone was recognized in the failed operation only, not when Google Cloud refuses the request itself.
- A used up quota was found out by a request that fails, with a failed node each time.

**Which of the first three it was is not known**: the log of the control computer could not be reached. They are concluded from the code.

## Decision

- **Silence is the sign of a hang**: an installation that prints nothing for 5 minutes (`toolsSilence`) is given up. Each step of `provision.sh` ends before that, so its own error comes first.
- **It has 12 minutes in all** (`toolsTimeout`), counted across restarts of the daemon (`ProvisionAt`), and 5 at least after one.
- **A connection without an answer for a minute ends** (`keepAlive` in `sshtunnel`), for the scripts of cloud nodes only.
- **A hang, a limit and a lost connection replace the machine once in the next zone** (`stuckError`), with the same single chance as [a machine that does not start](2026-12-31-a-machine-that-does-not-start-is-replaced.md).
- **So does a script that ends because of the machine**: `provision.sh` exits with 75 (`machineFault`) after a download without a connection or that crawls, a failure of `apt`, or a step that reached its limit. Since each step ends before the silence counts, this is how most hangs are seen. Any other error does not replace the machine: a missing version or checksum is missing everywhere.
- **The acceptance of a canary goes to the next account after any failure of the tools** (`CloudNode.InstallingTools`), since another provider may have an image with them.
- **The node shows the tool it is at**, and the log of the daemon gets each tool and, after a failure, the end of the output.
- **Google Cloud's quotas are read with the offer**: cores of the family, `CPUS_ALL_REGIONS`, disks, addresses and instances. What does not fit is refused with the numbers, and the next account is asked. Quotas hold for the region, so no other zone is tried. When they cannot be read, the request decides.
- **An acceptance waits up to 5 minutes for the node of an earlier one to go**, because that still counts against the quota.
- **A lock on the node keeps two installations apart**, since one whose connection was lost can go on for a while.

## Alternatives considered

- **Replace the machine after every error of the script**: simpler, but a release that upstream withdrew would cost a second machine each time and fail there too.
- **Only a shorter limit**: a slow and healthy installation would be cut off, and the reason would stay unknown.
- **Run the installation detached and ask for its log**: it would outlive a restart of the daemon. It needs a state on the node and a way to take it up again, for 4 minutes of work that can be repeated.
- **`pd-standard` disks when the SSD quota is used up**: they count against another quota. They are slow, and builds are what nodes are for.
- **Smaller disks**: more nodes in 500 GB. Their size follows [the compile load](../../../../docs/cloud-nodes.md) of two sessions.
- **Keepalives for every use of `ssh`**: hosts of users may sleep or have settings of their own.

## Consequences

- A hang costs about 6 minutes instead of 20 to 30.
- An offer at Google Cloud needs two more requests, and `compute.regions.get` and `compute.projects.get` for the check to work.
- The change of `provision.sh` makes all images again, and nodes run its layer `android` once more, which does nothing where the tools are current.
- The control computer makes the host with the version it runs, so all of this works there from its next update on.
- A node still installs its tools itself when its account sees no image. The image build puts them into a project of its own, so the nodes of another project need `cloud.gcp.images` and the right to read them.

## Verification

`TestToolsThatHangAreGivenUp`, `TestToolsSayHowFarTheyAre`, `TestGCPRefusesAtOnce` and `TestGCPQuotaIsReadBeforeTheRequest` in `packages/daemon/fleet/cloud`, `TestRunLinesTellsEachLineWhenItIsThere` in `packages/sshtunnel` and `TestCanaryGoesToTheNextCloud` in `packages/daemon/release/rollout` run against fakes. They create no real machine.

On 2026-12-31 `provision.sh` itself ran on a node in `asia-northeast1-a`, each time in an overlay of its disk: hosts that refuse the connection, a lock of `dpkg` that somebody holds and a step that hangs ended with 75, and a version that does not exist with 22. The limits and the number of retries were lowered for that. The same node had got its tools from plain Ubuntu in 95 seconds.

Which of Google Cloud's texts for a full zone comes with a refused request is assumed: no such answer was recorded.
