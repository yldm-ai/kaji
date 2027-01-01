# Agent Note: A request does not take the message one writes

Status: implemented

## Problem

While a permission waits, sending the composer's text denies it with the text as the reason. The rule looked only at the moment of sending. A request that appeared while the user wrote, or found a draft in the box, took the Return that was meant to send the message: it was denied with half a sentence of another matter, and the message was gone. The keys of the attention slot had the same trap in a worse form. When a card was answered, the next one took its place under the same key, so a held or repeated `a` approved a request nobody had read.

## Decision

`state.RequestReason` says for one message box whether its text is about the request on show. The text is a reason only when the user began it in an empty box while that very request had been on show for a second. Anything else is a message: it is sent or queued as always, and the request stays unanswered. The rule is decided when the text begins, not when it is sent, because that is when the user knows what they are writing. A reason the host did not take returns to the box and stays the reason for its request. Text the user chose instead of writing it is a message too, whenever it is chosen: a quick or suggested reply, a card run in the chat, the prompt for a conflict (`AppState.PutComposerDraft`). "OK, go ahead" used to deny the command it was meant to allow. A saved prompt inserted into the empty box is one too, while one inserted into a reason the user is writing belongs to that reason. The phone, whose box asks why the user says no while a request is on screen, offers no quick replies there. The composer, the reply box of Home and the phone's composer each have one; dictated and spoken text counts from the moment the user starts to speak.

A card that came by itself takes no key for half a second. A key that arrives in that time is swallowed and starts the time again, so that a key held down answers nothing. A card the user goes to with the stepper, the palette or a press takes keys at once. Home's list does the same for the card that follows an answered one.

The buttons that answer follow the same half second, `state.CardGuard`, which the phone's cards already had: the second half of a double click lands on the request that took the place of the first. `state.GuardCard` holds them for a card's own key and, in the lists of a bot's requests, for the row's place, as an answered row lets the next one move up. Home already holds its rows in place under the pointer. It covers the attention slot, questions and plans, Home, the pages of bots and groups, and the control desk of the Studio. The menu with Always allow on a row of Home answers only the request it was opened for. Presses that come too early do not start the time again, so a click that is repeated soon works.

`kaji attach` asks on the line where the user types. Text begun before a question appeared, or within the half second after it, stays a message, and the hint says that Enter sends it.

## Alternatives considered

- No denial by a sent message at all: it is the quickest way to tell an agent what to do instead, and the placeholder says so.
- A question before the denial: one more step in the normal case for a fault of the rare one.
- Decide at Return by how long the request has been there: a long sentence begun before the request would still be taken.

## Consequences

Whoever has a draft in the box and wants to deny with a reason empties the box first or presses Deny. A quick run through several cards waits half a second at each, by key and by click. The buttons do not look disabled in that time, as they would flicker with every new card.
