# Agent Note: Hosts have a role, and can be cordoned and drained

Status: implemented

## Problem

A computer that controls the fleet should not run its tasks. The pieces were there and did not add up to that. `placement.disabled` closed a host, but could only be set on the host itself and was mentioned in one help text. A taint keeps out only work that does not tolerate it. A swarm checked the taints of its lead's own computer and ignored that it was closed, so a swarm that was started on the control computer ran its workers there. To empty a computer for maintenance, a person had to watch its sessions.

## Decision

- **`placement.role` is `control`, `worker` or empty for both.** A control host takes no placed work, whatever that tolerates, and no swarm task that names it. A worker cannot be promoted or be a standby. The role says what a host may do; [which one is the control computer](../architecture/2026-12-27-one-control-computer.md) stays a separate fact, as a standby can be a control host too.
- **A cordon is `placement.disabled`.** It is the same promise, so there is no second flag. The role is apart from it, so that `uncordon` after maintenance does not open a control host.
- **A closed host of the lead gets no swarm workers**, as with its taints.
- **`kaji cluster` changes any host from any other** over the route that `--on` uses, with `placement.set.request`. That changes single fields, so two people who label a host at the same time do not undo each other, as they would by sending the whole config.
- **A drain cordons and waits.** It never stops a session. With `--move`, idle sessions go on elsewhere by the session move that a user can start too. The host stays cordoned whatever happens to the command.

## Alternatives considered

- **A built-in taint `control`**, as Kubernetes does it: no new concept. `--toleration '*'` and a swarm task that names the host would still get in, and the point is that nothing does.
- **Refuse everything on a control host, also what a user starts there**: a stronger promise. A person at that computer, its bots and its schedules would be locked out of it, and a wrong role could not be worked around.
- **Let the daemon run the drain**: it would go on without the command. It needs a state that survives restarts and a way to cancel it. The part that has to last is the cordon, and that does.
- **Drain by stopping sessions**, as with pods: it ends in bounded time. A session has spent money and holds unfinished work. `--timeout` ends the wait instead.

## Consequences

- What a user, a bot or a schedule starts on a control host by choosing it runs there.
- A swarm whose only computer is closed is refused when it starts. Before, it ran.
- A shared canvas is on the computer of its lead, so a lead on a control host cannot use one.
- An older app shows a control host as one that does not answer the question about new work.

## Verification

`TestCLIClusterRolesCordonAndDrain` runs the commands against two daemons, `TestSwarmStaysOffTheClosedHostOfItsLead` covers the swarm.
