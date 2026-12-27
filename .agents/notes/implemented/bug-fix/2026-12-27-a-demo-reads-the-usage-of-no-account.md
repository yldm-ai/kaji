# Agent Note: A demo reads the usage of no account

Status: implemented

## Problem

`kaji demo` says that only the built-in demo provider runs and that no agent account is used. Its Usage page still showed the quota of the accounts signed in on the computer: the usage sources find the credentials in the user's home folder, not in the home of the demo, and asked the vendors with them. A device paired with the demo, which is made for showing Kaji to others, then saw the real plan and its use.

## Decision

A daemon that rehearses, which is what a demo starts, has every source of account usage off. The local totals of the demo provider stay.

## Alternatives considered

- **Give the demo another HOME**: the shell, git and everything a demo session starts would run without the user's tools.
- **Show invented quotas**: they would look like a real account that does not exist.

## Consequences

The Usage page of a demo lists the demo provider only.

## Verification required

`TestPracticeOpening` reads the usage of a rehearsal and fails on any provider but the demo one.
