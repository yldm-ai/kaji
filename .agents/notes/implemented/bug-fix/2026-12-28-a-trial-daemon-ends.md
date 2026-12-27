# Agent Note: A trial daemon ends

Status: implemented

## Problem

Before a build reaches a node, `devrelease.ProbeBinary` starts it in an empty home and asks for its version. It waited 15 seconds. On a busy computer a program that had never run there took 20 and 38 seconds. `control.Start` then returned an error and left the process alone, and `Shutdown` found no daemon, because the PID record did not exist yet. The daemon came up afterwards, and nobody knew of it.

It was an official release with the default configuration, so it behaved like one. It updated itself from 0.2.1.138 to 0.2.1.169 within five hours, tried out each version in the same way, which left two more, and collected garbage. The Go build cache belongs to the user and not to the home, so three such daemons removed about 50 GB from it, each by its own clock, also what a release was compiling with.

## Decision

- **`control.StartOptions.EndLate` ends a daemon that is not ready in time.** Only trials set it. A daemon that somebody wants to use goes on starting, and the next look finds it.
- **A trial has a minute to start.**
- **A trial knows that it is one** (`devrelease.TrialEnv`). It does not update itself and does not collect garbage. It ends after ten minutes, in case the process that tries it out was killed.

## Alternatives considered

- **Only wait longer**: a computer can always be slower, and a killed rollout leaves the trial too.
- **End it with its parent**: a daemon runs in a session of its own and does not notice that its parent is gone. Asking for the parent again and again differs between systems.
- **Turn updates and garbage collection off in the `config.yaml` of the trial home**: the home would no longer be empty, and that a build starts in an empty home is what the trial shows.

## Consequences

- A build from before this change ignores the variable. The one that tries it out still ends it when it is late.
- Trials that are running already have to be ended by hand. Their homes are called `.trial-*` in the temporary directory.

## Verification

`TestStartEndsALateDaemon` starts a program that never gets ready. `TestATrialKeepsToItself` runs a daemon as a trial, which has no updater and ends by itself.
