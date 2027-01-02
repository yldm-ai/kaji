# Agent Note: OpenCode 2 runs where an older one comes first

Status: implemented

## Problem

Kaji needs OpenCode 2. A package manager may have installed version 1, and Kaji's message then names the installer of version 2. That installer puts the program into `~/.opencode/bin`, adds the folder to the user's shell profile and leaves version 1 where it is. A terminal runs version 2 from then on. The daemon that a service manager starts has no shell profile: it only appends that folder to its PATH ([the daemon completes its path](2026-12-26-the-daemon-completes-its-path.md)), so it went on finding version 1 and refusing it with the same advice.

alma had the same report from Linux (its postmortem 774), where the older version answered with an empty list of models.

## Decision

- **When the first `opencode` on the PATH is older than version 2, the first one of version 2 or later behind it runs.** Turns, the catalog of models, the list of earlier sessions and the entry in the settings, with its path, version and update, all mean the same program.
- **Through EveryAPI the same one runs.** EveryAPI starts the first `opencode` on its PATH, so OpenCode has a launch shim like [Codex](2026-12-27-everyapi-starts-the-codex-that-is-codex.md), which passes over version 1. A program that embeds the daemon without the `kaji` CLI has no shims and needs version 2 first.
- **A program that the user names stays.** The binary path in the settings and the command of a profile are not looked past, also when they name an old version.
- **Only a version that was read counts.** The first program is still let through when its version cannot be read, but another one is not taken on a guess.
- **A program that gives no version in time is asked again after 30 seconds.** The settings ask in the background, for up to 10 seconds. They waited 2 before and kept the missing answer, so on a busy computer OpenCode 2 stayed unknown and version 1 was refused until the daemon restarted. The catalog of models asks by itself, so its refusal of version 1 is kept only as long, not for the ten minutes of other catalogs.

## Alternatives considered

- **Put `~/.opencode/bin` first on the daemon's PATH**: one line, but it would replace every `opencode` a user put in front of it on purpose, and the PATH note promises that no program found before is replaced.
- **Ask the login shell which one it runs**, as alma does: right for all programs, but the PATH note has the reasons against reading the login shell in a service.

- **Only wait longer for the version**: a computer can always be busier, and the missing answer would still stay until a restart.

## Consequences

- With version 1 first, the daemon asks two or more programs for their version before a turn. Only version 2 is cached, so version 1 is asked each time, as before.

## Verification

- `TestOpenCodeRunsTheVersion2BehindAnOldOne` has version 1 alone, then version 2 behind it, then version 1 named in the settings. It fails without the change.
- `TestEveryAPIStartsTheOpenCode2BehindAnOldOne` runs a turn and the entry in the settings through EveryAPI.
- `TestAProgramTooSlowToSayItsVersionIsAskedAgain` has a version 2 whose first answer comes too late, and `TestACatalogReadTooEarlyIsReadAgain` a catalog that refused version 1 meanwhile.
- On 2027-01-02 the released 0.3.0.114 was run with a version 2 that took 40 seconds at first. Its version was known after 50 seconds, and the catalog's refusal still kept `opencode` unavailable.
- On 2027-01-01 the real 2.7.0 took 2.4 to 3.9 seconds for its version on a computer with 4 cores that was compiling, and was not found behind a stand-in for 1.19.6.
- On 2026-12-31 the real 1.19.6 and 2.7.0 were on one computer, and EveryAPI started 2.7.0 once it was found first.
