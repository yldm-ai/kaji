# Agent Note: Waiting work wakes a paused host

Status: implemented

## Problem

A free InstaBox machine pauses after 30 idle minutes. Kaji counted it as offline from then on, so it got no more work until a person woke it, also while work was queued for lack of a host.

The first request was a heartbeat: a small task at an interval below the idle time, and a pause and resume before the longest run of 480 minutes ends. The provider's terms for the free plan (section 2, read on 2027-01-02) forbid "artificial activity, such as scheduled pings, activity leases renewed from outside the Sandbox, or busy loops, to keep a Sandbox from pausing after inactivity", and to "pause and resume a Sandbox to reset its maximum runtime".

## Decision

- **Only work that waits wakes a host.** `hostWaker` has no timer. Placement wakes a host when no other one took the work, and a request that carries work for a named host (`wakesHost`) wakes that one. Readings, status and listings do not.
- **The user says how, in `wake_hosts` of config.yaml on the control computer**: a command by host. Like `node_credentials.tools` it is a shell command, so it is only set in the file, and saving the settings in a client keeps it.
- **A paused host goes before a new cloud node**, which costs money. Heavy work asks for the node first, because the size of a paused host may not be known.
- **Work that the host may not take does not wake it**, as far as its labels, taints, role and cordon were read before it paused. The same goes for the locality constraint that the placement advisor found: it is held against the last reading, because the advisor only sees hosts that are online.
- **One command at a time for each host.** All work that waits shares it. After a failure it is not run again for a minute, and the work says what the command said, such as the seconds left of a cooldown.
- **The link tries again at once** when the command succeeded (`LinkManager.Retry`), instead of after its pause of up to 30 seconds.

## Alternatives considered

- **A heartbeat with useful tasks, such as tests of main**: the machine would always be ready and the tests are real. Their interval would be chosen to keep the machine from pausing, which is what the terms forbid, and the account could be suspended.
- **The API of InstaBox built in**: no CLI on the control computer. It would need a key to be stored and serve one provider, where a command serves any.
- **Wake through an ordinary SSH connection**: no command to configure. The same connection would keep the machine awake by its traffic, every few seconds, for as long as Kaji is linked to it.
- **Recognize a pause by what the SSH gateway says, and wake only then**: a host that is off for another reason would not run the command. The reason is words of one gateway, and the command does nothing to a machine that runs.

## Consequences

- The machine has to be linked with a token that does not count as use. With another one Kaji's own readings keep it awake. Kaji cannot tell, so `docs/fleet.md` says it.
- Work that wakes a host starts later by the time that takes, and waits for up to 4 minutes for it.
- A host that never told its labels since the daemon started can be woken once for work that it then refuses.
- `kaji run --on <host>` opens a session before it says what it wants, so it does not wake the host. Placement with the label `kaji/host` does.
- Kaji does not follow the longest run of a machine. Work that still runs when it ends is paused with the machine.

## Verification

`packages/daemon/server/wake_test.go` runs two daemons, one behind a gateway that shuts like that of a paused machine: an idle host stays paused, one piece of work wakes it once and runs there, work it may not take and requests without work leave it alone, and a refused wake is named and not repeated.

On 2027-01-02 it was tried on the real machine, which had paused by itself after 30 idle minutes. Another daemon that took over as the control computer, with its links and readings, left it paused. Then one piece of work ran the command (2.3 seconds), started there 8 seconds after it was asked for, and finished; the command ran once.
