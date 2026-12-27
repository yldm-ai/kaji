# Agent Note: Go on after a turn that was cut short

Status: implemented

## Problem

A turn that was stopped, that ended with Kaji or that failed closes with a line that says so. On a computer the way on was to type "continue": the quick replies are in the menu of the send button. A phone has them over its message box.

## Decision

- **"Continue" stands over the empty message box of a computer after such a turn**, where the suggested replies stand, in front of them. Tab or a press puts it into the box, and Return sends it, as for every other reply offered there.
- **Only when the agent had begun**: one that had done nothing yet needs its message again, which the message itself offers.
- **Not after a failure with a way out of its own**: a sign-in, an account without credit, a service that was away, a limit.
- **Not while the session works, asks or has messages that wait**, and not over a text or an attachment.

It needs no model and no switch, unlike the suggested replies.

## Alternatives considered

- **Return on the empty box sends it, which its placeholder says**, as in alma: one Return too many after Stop would start the work that was just stopped, and Return also ends the composition of Chinese and Japanese.
- **A button in the line of the transcript**: it stays in the transcript after the conversation went on, and is out of reach of the keyboard.

## Consequences

The second chat of a split view does not offer it, as it has no suggestions either.

## Verification

`suggested_replies_test.go` in `apps/kaji/internal/state` and `TestKajiTurnEnds`, which takes it with Tab and sends it.
