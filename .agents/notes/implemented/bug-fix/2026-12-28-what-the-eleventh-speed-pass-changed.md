# Agent Note: What the eleventh speed pass changed by accident

Status: implemented

## Problem

#1447 rewrote hot paths of the daemon and meant to keep their behaviour. Read against the code before it, two places differ.

- A visual page gets its Content-Security-Policy at the start of `<head>`. The new scan of raw tags ended a tag's name at any byte up to the space, while HTML ends it only at a space, newline, carriage return, tab, form feed, `/` or `>`. `<head` followed by the character 1, a vertical tab or a zero byte was taken for the head, so the policy went behind it. A browser sees an unknown element of the body there and ignores a policy in the body, so the page could load from and send to any address.
- Muse streams reasoning in numbered parts. When an addition came for an earlier part, the text sent so far had not been written down yet, and the whole reasoning was sent a second time.

## Decision

- `rawStartTagKind` ends a name at exactly the characters HTML does.
- `applyDelta` writes down what was sent before it changes an earlier part. Such an addition cannot be shown in a text that only grows, so it sends nothing, as before the speed pass.

## Alternatives considered

- Taking the names from the tokenizer again: correct, but it lowercases and copies each name, which the speed pass removed on purpose.

## Consequences

A page with such a name in its source gets the policy before that element, in a head the browser makes for it. Both faults have tests that fail without their repair.
