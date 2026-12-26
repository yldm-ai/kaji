# Agent Note: The code size changes in place, and the demo waits longer

Status: implemented

## Problem

A change of the code size built the open editor and every open diff anew, because NSGo's views took their font size only once. They lost their scroll position, their cursor and their undo steps.

The demo workspace gave its daemon 15 seconds to answer. A busy computer needs more for the first start, and the app then stayed on its welcome page without a word.

## Decision

NSGo's editor and diff now follow a font size that changes (`FontSizeFunc`), so `atCodeSize`, which built them anew, is gone.

The demo waits up to a minute for its daemon.

## Alternatives considered

- Keeping the scroll position over the rebuild: the undo steps and the cursor would still be lost.
- An error after 15 seconds: the daemon does come up, so there is nothing for the user to repair.

## Consequences

A daemon that never comes up is noticed after a minute instead of after 15 seconds.
