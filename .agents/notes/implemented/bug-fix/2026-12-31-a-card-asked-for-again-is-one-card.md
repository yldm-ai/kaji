# Agent Note: A card asked for again is one card

Status: implemented

## Problem

The daemon adds a card and the connection drops before its answer arrives. The form and the planner say that saving failed and let the user press Save again, which added the same card a second time. With auto-run on, both cards started a session.

## Decision

- **`BoardCard.Key`** names the request for a new card. The client makes it once per form and once per proposal of a plan, and sends it with every try.
- **The daemon looks for the key among the cards of the board** before it adds one. It then edits the card it finds, so that what the user corrected before saving again is kept.
- **The key is stored with the card**, so a restart of the daemon between two tries changes nothing. Cards without a key, from the command line, agents and earlier clients, are added as before, and an earlier daemon ignores the field.

## Alternatives considered

- **Refuse a second card with the same title and prompt**: two equal cards can be wanted, and a corrected title gets past it.
- **Read the board again before the second try**: the client cannot tell its own card from one that somebody else added meanwhile.
- **The client chooses the card's ID**: a save with an ID means to edit, and an earlier daemon answers it with "not found".

## Consequences

- A card that was deleted between two tries is added again by the second one.

## Verification

`TestCardAskedForTwiceIsAddedOnce` and `TestSavingANewCardAgainIsTheSameRequest`.
