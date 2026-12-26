# Agent Note: The attention slot keeps the card on show

Status: implemented

## Problem

The slot above the message box shows one card at a time, the most urgent first, and permissions are more urgent than questions. Until the user stepped through the cards, the slot simply showed the first one. A permission that arrived while the user was answering a question took the question's place at once, under the pointer and under the keys of the slot. A press or Enter meant for the answer could then allow a command that nobody had read.

## Decision

The card that comes on show stays until it is answered or no longer waits, and only then the most urgent of the others follows. What arrives in between raises the count in the header. A card that is named before it is here still shows once it arrives.

## Alternatives considered

- **Ignore presses for a moment after a card came up**, as the cards on the phone do: this only covers a press that was already on its way, and the question would still be gone.
- **Keep the question only while its form was touched**: reading a question and then pressing Enter on the suggested answer touches nothing before the answer.

## Consequences

An urgent permission can wait behind a question that the user leaves open. The count and the session's row in the sidebar show it, and the step buttons go to it.

## Verification required

`TestAttentionSlotKeepsTheCardOnShow` covers the order of arrivals, and the scenarios of the slot answer cards one after another.
