# Agent Note: A demo inside the phone app

Status: implemented

## Problem

Kaji on a phone shows what happens on the user's computer. Without a paired computer there is one page with a button to pair, so nobody can look at the app first, and App Review, which has no computer with Kaji, cannot try it at all.

## Decision

`internal/system/demohost` is a computer that exists only in the app. It speaks the daemon's protocol over a transport within the process, so every page works unchanged. It has two projects and four sessions: one asks for permission, one asks a question, one works and one is done. Replies come from fixed words in the three languages of the app; no agent runs, no file is touched and nothing leaves the phone.

It is offered on the page without a computer, as long as none is saved. While it is open, a bar on every tab says so and leaves it with one tap, and the first line of each session says that it is part of a demo. Leaving it or pairing a computer removes it with all it showed.

## Alternatives considered

- A demo daemon on the internet: a server to run, and the app would send what a visitor types there.
- `packages/daemon` with its demo provider inside the app: it brings the whole daemon into the phone app, and its files on the device.
- A video for the reviewer instead: guideline 2.1 asks for access to the features of the app.

## Consequences

A new request the phone sends has to be answered by the demo too, or its page stays empty there. `demohost.Host` says of what it does not know that there is none, and of what it cannot do that it takes a computer with Kaji.

## Verification

`TestDemoAnswers`, `TestDemoChanges` and `TestDemoWords` in `internal/system/demohost`, `TestDemoStartsAndLeavesNothing` and `TestPairingEndsTheDemo` in `internal/state`, and `TestDemoIsNamedAndLeftWithOneTap` on the page. `TestKajiMobileDemo` opens every page with the demo and fails when one shows a refusal.
