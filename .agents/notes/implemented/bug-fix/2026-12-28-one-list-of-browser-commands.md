# Agent Note: One list of browser commands

Status: implemented

## Problem

The check of a browser command refused `downloads` and `take_download` as unknown, so an agent could neither list nor keep what a page had downloaded (#1299). #1347 had replaced the walk over `BrowserAutomationCommandNames` by a switch with a list of its own, in which the two are missing. `TestPass10BrowserValidatorsParity` failed on `main` for this reason.

## Decision

The check walks `BrowserAutomationCommandNames` again, so a new command cannot be missing in one of two lists.

## Alternatives considered

- **Add the two names to the switch.** The next command would be forgotten in the same way, and comparing some two dozen short names costs nothing next to a browser command.

## Consequences

None besides the repair.

## Verification

`TestPass10BrowserValidatorsParity` asks for every name of the list and passes again.
