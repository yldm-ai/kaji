# Agent Note: Switched content has a name

Status: implemented

## Problem

When a `core.Dynamic` runs again, NSGo hands the native views of the last run on to the new one: to a view with the same `TestID`, or without one to the next view of the same kind. Scroll offset, focus and typed text go with them. That is right while the same thing shows with news about it. Where the run shows another thing, the other thing opened as far down as the last one was, and the focus stayed on a button that now belonged to it: in the Studio's control room a second Enter allowed the next command too, and in the Git tab it pressed the button of the workspace that had just been opened.

## Decision

- A `Dynamic` that goes from one thing to another returns a view whose `TestID` names the thing: `tool-of-<workspace>`, `studio-ctrl-perm-card-<request>`, `studio-ctrl-card-<employee>`, `phone-host-<host>`, `gear-items-<page>`. Nothing below a view with another name is handed on.
- The names are of the thing alone. News about it leaves the name as it is, so the place, the focus and an unfinished text stay.
- The buttons keep their own `TestID`s, which the tests and automation use.
- `state.CardGuard` stays: it is against the second half of a double click, which lands on what is under the pointer and needs no focus.

## Alternatives considered

- `TestID`s with the request in them on each button: one that is forgotten answers for somebody, and the scroll view and the fields around the buttons are handed on all the same.
- `core.Each` with one entry, keyed by the thing, hands nothing on either. It says "list" where there is none, and keeps the content of a run whose signals changed.

## Verification

- `TestASecondEnterAnswersOnlyOneRequest`, `TestAnotherWorkspaceHasToolsOfItsOwn`, `TestAnotherEmployeesCardStartsAtItsTop`, `TestAnotherPartOfAMissionStartsAtItsTop`, `TestAnotherPartOfOperationsStartsAtItsTop`, `TestAnotherComputerHasPagesOfItsOwn` and `TestAnotherPageOfGearStartsAtItsTop` fail without the names.

## Consequences

- Whoever answers requests with the keyboard goes to the next one with Tab.
- A row of Home is one view for as long as the workspace asks, so its buttons keep the focus from one request to the next, and only `state.CardGuard` stands between them.
- A new `Dynamic` over a chosen thing needs a name too, and nothing checks that but a test.
