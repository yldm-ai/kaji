# Agent Note: Work that waits for a host follows the control computer

Status: implemented

## Problem

Work that a worker of the fleet was asked for waits at the [control computer](../architecture/2026-12-27-one-control-computer.md) while no host has room. It was lost when the role moved in that time:

- The former control computer follows only itself from then on. It went on looking for a host among one, and the work failed after minutes with "no host has room", also when others were idle.
- A request that was sent again after a restart was refused with "not the control computer any more", and the asking daemon took that for the end of the work.
- When the control computer was gone for good, the asking daemon gave up after two minutes. A standby takes over after three, so a takeover always came too late.

The same note says that nothing depends on the control computer. That held for new work and not for work that already waited there.

## Decision

- **A daemon without the role hands the work back** with an error that says it has started nothing (`protocol.ControlMovedText`). It still answers from its receipt what it did start. The asking daemon waits until it hears of the new control computer and asks that one.
- **Work is placed anew when its control computer is gone and had not told of a host for it.** The news "Starting on …" is written into the receipt of the asking daemon (`PlacementReceipt.Starting`). With it, the work may be at work somewhere, and it fails as before, with the reason. Without it, nothing was started: a wait ends with the link of the one who asked.
- **Work that waits on a worker goes to the control computer as soon as one answers again**, be it the former or a new one.
- **Work that lost its control computer waits for the next one for as long as work waits for a busy host**, also on a computer that takes no automatic work itself. Without this it failed there at once, as no host was left that could ever take it, although another computer had the role already or was about to take it. When the new one is known by then, it is asked before the work is placed here.

## Alternatives considered

- **Wait longer than a standby takes**: no new state. A fleet without a standby would hold the work for nobody, and a control computer that comes back without the role refuses it anyway.
- **Ask every host whether it has the work**, as they keep a receipt by key: it would also settle work that had a host. The one host that cannot be asked is the control computer, which may have started the work itself.
- **Copy the queue of the control computer to the standby**: the standby could go on at once. The asking daemon has the work in its own queue already, so there would be two owners.

## Consequences

- A control computer of an earlier version answers with the old text, which does not say whether it started the work. That still fails.
- When the link breaks in the moment between the choice of a host and the news of it, the work can start twice. The creation ends with the same link, so this takes both within milliseconds.
- Work can wait longer in all, because the limits of a wait begin anew at the next control computer.

## Verification

`TestWaitingWorkFollowsTheControlComputer` moves the role while work waits, once with the former control computer there and three times with it gone (asked on an open computer, on a closed one, and there with a late takeover), and looks for exactly one workspace. `TestStartedWorkIsNotPlacedAgain` covers the work that had a host.
