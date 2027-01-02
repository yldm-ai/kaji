# Agent Note: The brain stays local and the cloud builds

Status: implemented

## Problem

A cloud node runs whole sessions: agent, checkout and builds. Nobody is signed in to a subscription there, and nobody may be, as a machine that is made and destroyed by a pool is no place for a personal sign-in. So every session on a node is paid by token through EveryAPI, while the subscriptions on the owner's computers are idle, because those computers are full. They are full of builds, not of agents: a Claude Code process with its launcher was measured at 0.25 GB of memory and 23 seconds of CPU in four hours, and one `go test ./...` takes all cores for minutes. The owner decided on 2027-01-01 to use the subscriptions, write code locally and build in the cloud.

## Decision

- **The agent, its sign-in and the checkout that counts stay on the owner's computers.** A cloud node gets files and a command, and returns output and an exit code. It is an execution sandbox in the sense of where work runs, not of isolation: there is no container around a command.
- **The client sends a state, not a stream of edits.** `git.SandboxSnapshot` makes a commit of the working tree that is under no branch, `SandboxSource.Bundle` packs what the node lacks, and `git.WriteSandboxTree` checks it out in a folder that belongs to this one checkout. Ignored files stay in that folder, so builds are incremental. The transfer uses the link between the hosts. The node needs no access to the repository.
- **A command is a process of its own** (`packages/daemon/fleet/sandbox`): `setsid`, output to a file, exit code to a file that appears by a rename. Nothing in the daemon's memory is needed to go on. The client reads from a byte offset with a long poll (`sandbox.read`), which makes every interruption the same case: ask again from the offset.
- **The client makes the ID of a command.** `sandbox.start` with a known ID returns the command that runs, so a start whose answer was lost is sent again without a second run. The commit of a snapshot names the ID too, as Git makes no bundle without anything new in it.
- **No subscription sign-in is ever sent, and a node that has one must refuse.** `sandbox.SignIns` looks before each prepare and start. The environment of a command is a list of allowed names (`protocol.SandboxEnvironment`), not a list of forbidden ones.
- **The capacity of a brain host follows what an agent takes** (`placement.builds_elsewhere`): 0.25 cores and 0.75 GB for a session, and at most four sessions for each core as far as the memory goes. The readings of the machine go first as before (`placement.Gauge`). The setting also tells new sessions where to build, because a host that counts sessions as light while they build there would be overloaded.
- **A session that is older than the setting is told with its next prompt**, once for each run of the daemon. Only new sessions heard of it at first, in their system prompt, so on 2027-01-02 the sessions that a computer had when the setting came kept building there. The system prompt of an older session stays as it is, because it belongs to the process of the agent: a change starts that process again in every session and ends the commands it left running.
- **EveryAPI is the overflow** (`cloud_pool.overflow_only`): cloud nodes come last in the order, the pool grows for a session only when no own host takes it, and `protocol.OverflowProvider` turns the agent into the same one through EveryAPI. The receipt of the placement keeps that, so a repeated request gets the same.
- **The control computer says which hosts are cloud nodes** (`PlacementHost.Cloud`). Only there the ID of a node begins with `cloud-`. The other computers reach it under its server ID, so `kaji sandbox run` without `--on`, which went by the ID at first, found no node on any of them.
- **Both settings are off by default.** An update changes nothing for anyone.

## Alternatives considered

- **Sign in to the subscription on each node**: no new mechanism, and the sessions there are complete. The sign-in would be on machines that run any code of any project, and one account would be used from many addresses that change, which a provider may take for a stolen sign-in.
- **A proxy on the owner's computer that lends the sign-in to nodes**: agents could run anywhere. Every session then still depends on that computer, its sign-in can be used by whatever runs on a node, and whether the terms of a subscription allow that is unchecked.
- **Mount the node's folder here, or sync files both ways (sshfs, Mutagen)**: results of a build would come back too. Each read of the agent would cross the network, or two copies could both change, and a broken connection then leaves files in doubt instead of output.
- **`ssh` and `rsync` from a script**: both are there. A command ends with its connection, nothing knows that the node is busy and keeps it from being destroyed, and hosts that are reached through another host or a tunnel need settings of their own.
- **Give the node a session with a shell tool only**: placement, history and the apps would know it. It needs an agent there for work that has no decisions in it.
- **Push a branch and let CI build**: no machines to look after. It takes minutes before the first line, needs a commit for each try, and has no warm build cache.
- **Wrap the shell tool of each agent so that builds are sent away without the agent knowing**: no agent could forget it. Which commands are builds has to be guessed, and a wrong guess changes the files in the wrong place. The instruction is open, and the agent sees where a command ran.

## Consequences

- The number of agents is no longer tied to the number of builds that the same computer can do, and no build needs a paid token.
- An agent that ignores the instruction builds on a host that counts it as light. The gauge then closes the host for new sessions, and the balance of overloaded hosts applies.
- Files that a command makes stay on the node, and so do changes of a formatter or generator. Submodules, LFS files and ignored files are not sent.
- The first bundle of a repository that the node has no clone of carries its whole history, up to 1 GiB.
- Nodes still get an EveryAPI token and deploy keys by default, which a command can read. `everyapi_quota_usd: 0` and `github: off` make nodes without them; to make that the default is a later step, once overflow is measured.
- A session runs the `kaji` on its `PATH`, which finds the default home. With a daemon of another home, the session has to be given both.
- A node needs the daemon of this version. An older one is passed over, and `--on` says so.
- Later steps: the pool grows for waiting commands, chosen files come back, and commands run in a container.

## Verification

- `packages/daemon/fleet/sandbox` runs real Git and processes: files as they are, reuse of build results, a command that outlives the daemon or ends without one, stop and time limit with children, the line for a place, a repeated start, the refusal with a sign-in.
- `TestSandboxOverALinkThatBreaks`, `TestCLISandboxGoesOnAfterALostConnection`, `TestCloudNodesAreForOverflow`, `TestBrainCapacity` and `TestSessionIsToldWhereToBuild` cover the rest.

On 2027-01-01 it ran between a Mac Studio (10 cores) and two nodes of the pool at Google Cloud (e2-standard-4, Linux), with daemons of this branch beside the installed ones:

| Check | Result |
| --- | --- |
| First command for this repository on a node without a clone | 262 MB sent, accepted after 11.6 s; later ones after 0.2 to 0.3 s |
| `go build` of the CLI and the tests of two packages, with a file that is not committed | the file is there, cold build 236 s, the next one 80 s |
| SSH tunnel cut for 20 s during that build | read on 42 s after the cut, exit code 3 as the command gave it |
| Daemon of the node killed (`kill -9`) and away for over a minute | the command ended meanwhile; all 30 lines in order, exit code 7 |
| Daemon here killed and started again | read on after 6 s, 15 of 15 lines, exit code 5 |
| SIGTERM to the client, then `attach --from 6` | only the rest of the output, exit code 6 |
| A local Claude Code session with the setting on, asked to fix a bug and run the tests | it edited here and ran `kaji sandbox run` by itself; the test logged the host name of the node |
| A node with a Claude sign-in (a made-up one) | refuses and names the file |
| The four nodes of the pool that were up | no sign-in to a subscription on any |
| Capacity of the Mac, measured in turns | at most 10 sessions become 40; free slots at that moment 4 become 7, where its memory is the limit |

The daemons of this check were not the ones that manage the nodes, so `cloud_pool.overflow_only` and the choice of a node without `--on` ran in tests only. One node was destroyed as idle during the check for the same reason.
