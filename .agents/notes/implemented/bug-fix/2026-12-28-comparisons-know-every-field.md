# Agent Note: Comparisons know every field

Status: implemented

## Problem

Lists and memos skip what compares equal, and since #1298 a hundred hand-written functions say what is equal. A field that such a function does not name changes without the screen. A message to the workers of a swarm left its field and did not appear until a task or the budget changed, and neither did the note that a cost is not known. The sidebar and the board compared a workspace by a selection of its fields, which had gone wrong once already for commits that are not merged.

Some functions had a test that changes each field in turn. It covered two packages and did not look at fields a package keeps to itself.

## Decision

- `fieldcheck.EveryField` runs for every comparison of two structs in the app, one `TestEqualityLooksAtEveryField` in each package. It also changes unexported fields. `fieldcheck.OnlyFields` is for the two rows that show a small part of a large type, a waiting terminal and a repository in a folder. A field left out on purpose is named in the test, and the test fails when such an exception is no longer needed.
- **A type has one comparison.** Those of protocol types and of the state's own types lie in `apps/internal/state/each_equal.go`, beside their field checks, and the ui packages call them. A ui package compares only the rows it makes itself. A type that a single screen compares may keep its comparison beside that screen, such as the tasks of a swarm in `workspace/swarm.go`, until a second package needs it. `sameCheckout` in the repository pane is no copy: it leaves fields out on purpose, and has a test of its own.
- `EqualSwarm` compares the messages and whether the cost is known, `EqualFileEntry` whether a folder is a further one, and the pull request of the sidebar when it was merged.
- The sidebar's sections and the board use the full comparison of a workspace instead of selections of their own.

## Alternatives considered

- **`reflect.DeepEqual` everywhere**: it cannot forget a field, but it is slower and reads two empty lists, one nil, as different. #1298 exists because these comparisons run for every row on every update.
- **A copy in each package**, as it was at first: about 1,100 lines more than one copy of each needs, and a new field of a session had to be added in up to four places before the tests passed. The copies had not drifted apart, only because each had its own field check.
- **Generate the functions from the types**: a generator for a hundred functions with a few exceptions is more to keep than one test.

## Consequences

A new field of a compared type fails the tests until its function knows it. Comparisons by key alone stay as they are where the item cannot change under its key: messages of the browser console, requests in the deck of the phone. The sidebar is told of more changes than before, and each row still redraws only when its own workspace changed.

## Verification

`TestEqualityLooksAtEveryField` in all packages, `TestSameCheckoutLooksAtWhatTheRepositoryShows` and the scenario `TestKajiSwarmPanel`, which failed under load before.
