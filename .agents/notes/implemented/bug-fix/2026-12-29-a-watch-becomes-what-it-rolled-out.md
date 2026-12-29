# Agent Note: A watch becomes what it rolled out

Status: implemented

## Problem

`kaji rollout watch` brings each merge to all computers and stayed what it was itself. As a service it runs for weeks, and a restart starts the same file again. A repair of the rollout, such as waiting for disk space before the checks, was on every daemon and yet had no effect, because the watch that does the work still was the version somebody had copied there long ago.

## Decision

- **After a rollout that worked on this computer the watch replaces its own program by that version and goes on with the same arguments.** The build is on the disk already and was checked by the daemon's own update, which is why no other computer counts.
- **It replaces the process (`execve`) and does not end it.** launchd and systemd see the same PID, so it does not matter whether they start a service again that ended well. The environment stays too, which is the only place the signing key is in.
- **The new file is written beside the old one and renamed.** macOS ends a process whose signed file gets other content, and an interrupted copy would leave a service that cannot start. The old one stays as `<program>.previous`.
- **The new program has to prove itself before and after.** It has to print the version that was rolled out, and has to run the start with the same arguments up to the lock (`--rehearse`, a hidden flag), which finds a flag or a setting that it no longer takes. For its first minute it is on trial, which `renewal.json` records. When it returns an error, it puts the previous one back and becomes it. When it crashes, the next start of the service finds the trial open and does the same. A restart of the computer ends the watch as well and is no crash: the record names the boot, as that of the daemon does (`selfupdate.BootID`), and in another boot the trial begins again. A version that did not take over is not tried again, the next one is.
- **Only between two steps.** The loop of the watch does one thing at a time, so nothing is built, checked or rolled out there. Uploads run beside it, and the renewal waits for the one under way and for a release that was not tried yet.
- **What the next step needs is on the disk.** The pending commit, the failed one and the publication were there already. The build that was prepared during a rollout, or that it failed, is now part of `state.json`.
- **Nothing happens when the version is older or when nothing of the command changed** between the two commits (`apps/cli`, `packages` and the workspace files, without tests).
- **A program that belongs to something else is not touched**: the one in the desktop app, which would break its signature, and the versions the daemon keeps. The log says so once.

## Alternatives considered

- **End the watch and have the service start it**: the service on the computer that rolls out Kaji starts it again only after a failure, so each renewal would have to look like one, and a watch in a terminal would just be gone.
- **Start the watch from the file that the daemon runs**: that needs a change to each service, and the daemon removes its old versions while the watch may still run one.
- **The trial of the daemon's own update (`selfupdate`)**: it is about a daemon that is asked for its health and has a home of its own. The watch has neither. Whether a platform can replace a running program, the name of the boot and the comparison of versions are shared.

## Consequences

- A fault that shows only after the first minute stays until somebody puts the previous file back, or until the next merge repairs it.
- The watch that is replaced for the first time has to be new enough to know how, so this version is put there by hand once.

## Verification

- `TestAWatchBecomesWhatItRolledOut` builds real programs with different versions and faults and runs them as processes: the PID stays, the previous file is kept, an older version and one without a change do nothing, and a wrong version, a failed rehearsal, an error at the start and a crash each end with the previous version at work.
- `TestAPreparedBuildOutlivesTheWatch` stops a watch with a prepared build and starts another one, which rolls it out without building it again.
- `TestAnUploadHoldsTheRenewalBack`, `TestOnlyChangesOfTheCommandRenewAWatch`, `TestARehearsalOfTheRolloutWatch` and `TestOnlyAProgramOfItsOwnIsReplaced` cover the conditions, and `TestARestartOfTheComputerIsNoCrashOfAWatch` a restart of the computer.
- It was not tried under a real service of launchd or systemd.
