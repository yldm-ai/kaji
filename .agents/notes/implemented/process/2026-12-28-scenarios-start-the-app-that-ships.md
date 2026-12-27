# Agent Note: Scenarios start the app that ships

Status: implemented

## Problem

Kaji Desktop got a layout of its own, and the older one became Kaji Studio. The headless scenarios went on to start the older one, so they said nothing about what most users have on screen. Of 458 scenarios, 147 failed when they were started in Kaji Desktop. Most of them only looked in the old place, but switches without effect and a refused button were among them as well.

## Decision

`fixture.Root` and `fixture.RootOf` start Kaji Desktop on a computer and the phone's app on a phone. What differs says so in the scenario:

- `fixture.InStudio(t)` starts Kaji Studio, for the world, the company and other parts that only it has.
- `fixture.InShells(t, …)` runs a scenario in both, for what both have in a layout of their own.
- `fixture.RootFor` and `fixture.StartPhoneTestAppOn` start the phone's app also in a real window, whose idiom wins over `nsgotest.Idiom`.

A scenario that does not find its view is judged first: the view moved (the scenario follows it), only Kaji Studio has it (it starts there), or users lost it (the app is repaired). `fixture.WaitForConfig` reads the agent, model, effort and mode from the accessible name of the composer's chip, which always has all of them. The chip itself shows what it has room for.

## Alternatives considered

- **Run every scenario in both layouts**: it doubles a round of about half an hour. Most scenarios are about the daemon and shared screens, which do not differ.
- **Keep the old layout as the default and add new scenarios for Kaji Desktop**: the shipped app would stay the exception, and a new scenario would test the other one by itself.

## Consequences

- A change of the layout of Kaji Desktop breaks scenarios at once, as #1148 did with nine of them.
- Kaji Studio is covered by fewer scenarios than before.

## Verification

The full round on a Mac went from 300 passed, 147 failed and 11 skipped to 471 passed, 1 failed and 11 skipped, and the last failure was repaired in #1163. The scenarios that #1148 broke ran again after their repair.
