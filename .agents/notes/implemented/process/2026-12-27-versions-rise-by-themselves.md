# Agent Note: Versions rise by themselves

Status: implemented

## Problem

A release raised only BUILD by itself. MAJOR, MINOR and PATCH came from `apps/kaji/nsgo.yaml`, which somebody had to edit, and nobody did: 0.2.0 stood for more than 180 releases with about 200 new features within three days. The number told a user nothing about whether anything new had come.

## Decision

`.github/scripts/next-version.sh` raises the version from the newest release, by the titles of the commits since then:

- **MINOR** for a breaking change (`!` after the type in the title, or a `BREAKING CHANGE:` line), and for a new feature (`feat`) 7 days after MINOR last rose.
- **PATCH** for a new feature a day after PATCH last rose.
- **BUILD** for everything else, from 100 as [before](2026-12-25-release-build-numbers.md).

The days are those between the commits that are released, not the time at which the script runs, so a commit gets the same version whenever it is asked for.

A version in `nsgo.yaml` above the newest release is still taken. Two things happen only that way. MAJOR rises by hand, because 1.0 is a promise and not a count. A release that raises `MinProtocolVersion` is refused without it, as before: apps install every release by themselves, and one that shuts out older apps needs somebody's decision.

`kaji rollout` and `release-on-main.yml` both read the script from the commit they release, so neither needs an update of its own.

## Alternatives considered

- **PATCH or MINOR for every release with a feature, as semantic versioning has it**: it is the usual rule. With ten and more releases a day, nearly all with a feature, MINOR would reach three digits within days, and BUILD would lose its meaning.
- **MINOR every day**: it shows progress, but 0.30 after a month says no more than 0.2.0 did.
- **Write the new version back to `nsgo.yaml`**: the file would always name the current version. Each release would need a commit on main, which starts the next release.
- **A tool such as release-please or semantic-release**: they know neither versions of four numbers, which installed daemons insist on, nor a limit per day.

## Consequences

- The version in `nsgo.yaml` falls behind the released one. Local builds number themselves after the newest release tag, so they do not show it.
- A wrong type in the title of a pull request gives a wrong number. Only `!` has an effect at once.
- "What's new" does not open more often. It follows the sections of `CHANGELOG.md`, which are still begun by hand, and the newest section can carry a lower version than the app.
- MINOR reaches two digits after about two months. GitHub can then list the releases of one day in the wrong order once, as described in the note on BUILD.

## Verification

`.github/scripts/next-version_test.sh` covers each rule and its limits in days, titles that only look like a feature, a raised protocol version and a version raised by hand. With the released tags, the commit that was the newest of main got 0.2.1.100.
