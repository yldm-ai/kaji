# Agent Note: NSGo by its release, without what only a nightly has

Status: implemented

## Problem

Kaji followed NSGo's nightlies. Release 0.8.0 was cut from a branch, so it lacks 64 commits of the nightly that Kaji required last, and Kaji was written on some of them.

## Decision

- Every module requires NSGo `v0.8.0`, the same version, and the libraries of nsgo-dev at commits that accept it.
- Trusting a certificate in a browser tab is out, with its texts, because the release has no API for it. [Its note](../../proposed/feature/2026-12-28-trust-a-certificate-for-one-tab.md) says how it comes back. The removal is a commit of its own, to be reverted.
- Every client has a copy of `apps/resources`, as the release knows no `resources` in an `nsgo.yaml` and refuses the file. That is a commit of its own too, to be reverted.
- nsgo-agio stays at the branch commit `c62fe247f2ba`. Its main has no `Driver.ApproveTool`, and without that Kaji's own agent would run commands that nobody allowed.

## Alternatives considered

- Stay on the nightly until 0.8.1: nothing is lost, as long as the libraries of nsgo-dev stay where they are too, whose newer commits require the release. A nightly gets no fixes of its own.
- Copy the missing web view and text view code into Kaji: both are in NSGo's platform code, which an app cannot replace.

## Consequences

- Two tests stay red until 0.8.1, as what they check is broken in the release: `TestDesktopFindInMarkdown` (the search in a rendered document does not count matches outside the window) and `TestLinkedPictureSize` (a wide picture inside a line of text is not made to fit).
- The `.deb` has no AppArmor profile again, which web views need on Ubuntu 24.04 and later.
- The next upgrade looks at agio's main first: once it has `ApproveTool`, the pin goes.
