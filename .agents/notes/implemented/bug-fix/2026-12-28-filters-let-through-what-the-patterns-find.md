# Agent Note: The filters in front of the secret patterns let through all that the patterns find

Status: implemented

## Problem

The speed work put hand-written filters in front of the regexps that take credentials out of what a bot remembers and imports, and in front of the one that escapes the tags of the block around a message from outside. A filter may only skip a text in which its regexp finds nothing. Two did more than that:

- The filter for tokens skipped every text under 19 bytes. The shortest token the pattern takes, a Slack token with 12 characters, has 17, so it stayed in the memory when it stood alone in its line.
- The filters compare bytes, but a case-insensitive regexp also takes ſ (U+017F) for an s and the Kelvin sign (U+212A) for a k. A tag written with one of them was no longer escaped, and a model reads it as the same tag.

## Decision

- The token filter begins at 17 bytes.
- A text with one of the two characters goes on to the regexp, in the filters of a bot's memory, of the block around outside text and of the values of a webhook.
- `TestSecretFiltersPassWhatThePatternsFind` takes its texts from the patterns themselves: the shortest text for every alternative and option, with every fold. A pattern that is added is held against the filter without a change to the test.

## Alternatives considered

- **Drop the filters**: every message and every memory would go through the regexps again, which the filters save for almost all of them.
- **Fold the two characters before the filter**: that copies the text, and the regexp has to see it as it was written anyway.
- **Work out the shortest length at start from the patterns**: the length is one of several conditions of the filter, and the test covers all of them.

## Consequences

A text with ſ or the Kelvin sign costs one more pass of the regexp. Other filters in front of secret patterns were read: the webhook one had its length right, the diagnostics have none, and deploy logs, notes and the terminal compare with the stored values instead of patterns.

## Verification required

`TestSecretFiltersPassWhatThePatternsFind`, `TestOutsideTextStaysInItsBlock`, `TestWebhookMayContainCredentialParity`.
