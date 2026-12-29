# Agent Note: A slide belongs to one element

Status: implemented

## Problem

A disclosure, a panel or a filter slides the views it moves (`motion.Reflow`, `motion.Reveal`). NSGo ties a layout animation to one element, `Ref.AnimateLayout`: it covers what changes in that element and what the element pushes or resizes around it, and the rest lands at once. So every place that slides has to say what it moves. The first move to this contract put the ref on the root of most screens, where everything that changes in the same moment still slides, and on the button of a section, which does not hold the rows it folds, so sections did not slide at all.

## Decision

- `motion.Reveal` is the first choice for content that comes and goes. It builds a view around the content, and that view pushes its neighbours. Where the parent sizes or separates the content (rows in a gap, a part that grows), `In` names the parent, and no view is added.
- A section gives its own card as `In` to the disclosures among its rows, in every look (`motion.Divided`). Callers name nothing there.
- `motion.Fold(cx, ref, open)` is for a container that holds many rows, or that takes another size itself: a section, a folder tree, a text that shows all its lines. `ref` is on that container.
- `motion.Reflow(cx, ref, track)` is for what no single disclosure decides: the order or the grouping of a list, or the panels beside a pane. `ref` is on the smallest container that stays and holds all that these signals move.
- A ref for a slide does not stand on the root of a window or a page when a smaller container holds what moves. The root compiles, and brings back the slide of everything.
- `motion.Button` slides nothing by itself, though it knows that it is `Expanded`: a button does not hold what it opens.
- Only `Update` is set, never `Create` or `Delete`. What leaves is gone at once and takes no presses.

## Alternatives considered

- One ref on the root of each screen. It is the smallest change and keeps every slide as it was. Rejected, since unrelated changes go on sliding, which is what the new contract ends.
- `Reveal` puts a ref on the element that it shows or hides, and adds no view. The layout is always that of a plain `Show`, and no caller needs `In`. Rejected, since it has to render components to get to their element and to know every kind of element that takes a ref, while the view with `In` says the same in a few lines.
- The button of a section slides the container that it stands in. Rejected, since a button cannot tell which one holds the rows.

## Consequences

- A `Reveal` without `In` cuts its content off from the gap and the free space of the parent. `TestRevealLaysOutLikeShow` has the cases that need `In` and those that do not.
- A view beside the container that is stretched to its height is resized with it, and what it holds slides too.
- The slide counts for the next commit only: the signal that starts it has to change in the same turn as what it moves. Work that answers later, like a diff that is loaded again, lands at once.
