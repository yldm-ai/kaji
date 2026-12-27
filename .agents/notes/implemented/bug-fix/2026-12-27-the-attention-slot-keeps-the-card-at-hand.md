# Agent Note: The attention slot keeps the card at hand

Status: implemented

## Problem

The slot above the message box shows one card at a time, the most urgent first, and permissions are more urgent than questions. Until the user stepped through the cards, the slot simply showed the first one. A permission that arrived while the user was answering a question took the question's place at once, under the pointer and under the keys of the slot. A press or Enter meant for the answer could then allow a command that nobody had read.

## Decision

The most urgent card still comes first, except while the user is about to answer the one on show: the pointer is over the slot, its keys have the keyboard, or the question's form holds something the user picked or wrote. That card then stays until it no longer waits or the user turns away from it, and what arrives in between raises the count in the header.

## Alternatives considered

- **Keep whatever card is on show until it is answered**: a permission would then wait behind a question that the user left open to do something else, although it takes one press.
- **Ignore presses for a moment after a card came up**, as the cards on the phone do: this only covers a press that was already on its way, and the question would still be gone.

## Consequences

A question whose answer was begun keeps the slot while the user is elsewhere in the workspace. The count and the session's row in the sidebar show that more waits, and the step buttons go to it. A press that was already on its way when a card was answered can still reach the next card.

## Verification required

`TestAttentionSlotKeepsTheCardAtHand` covers the order of arrivals, and the scenario `AttentionSlot` answers several cards one after another by the pointer and the keys.
