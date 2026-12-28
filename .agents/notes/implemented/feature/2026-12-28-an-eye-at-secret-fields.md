# Agent Note: An eye at secret fields

Status: implemented

## Problem

A key or password that is typed or pasted into a masked field cannot be checked. Only the passwords of computers and the secrets of a workspace could be shown, each in its own way: a button beside the field and a checkbox under it. Both swapped the field for another one, which took the caret and the focus away.

## Decision

`motion.Input` draws an eye inside the end of every field that is `Masked`, on computers and phones. The two older ways are gone.

- The eye changes `MaskedFunc` of the same field, so its text and focus stay.
- A field that becomes empty is masked again. The next key is not shown by the eye that was pressed for the last one.
- A field that is saved as the focus leaves it (`OnBlur`, the key of the picture service) has no eye. On Linux and phones the press on the eye takes the focus, so the key would be saved and the field emptied instead of shown.

## Alternatives considered

- **A field with an eye in NSGo**: NSGo has all parts of it, a mask that can change and a button, and the look of the field is Kaji's own, so nothing is missing in the framework.
- **A type of its own for secret fields**: the phone's settings and other forms recognise `motion.Input` by its type and would not lay it out, and a new masked field could be written without the eye.

## Consequences

- A new masked field gets the eye by itself.
- Test identifiers: the eye is the field's with `-eye`.

## Verification

`TestMaskedInputHasAnEye` types, shows, hides and empties a field and checks that the eye lies inside it.
