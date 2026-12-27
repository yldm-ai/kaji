# Agent Note: A piece of a long turn costs one row

Status: implemented

## Problem

An agent's turn is often one run of a few hundred steps, of which a dozen are on screen. The turns before it come from the cache of settled turns, but the turn that runs was laid out anew with every piece of its reply, and each group copied all of its rows, so that what is shown does not change along with the timeline (see "Shown rows are kept apart from the timeline"). With 300 steps a piece copied 230 to 380 KB, on the desktop and on the phone, where a turn of 5 steps takes 8 KB. The lists then compared all those copies by value.

## Decision

- `chatview` keeps the rows a conversation showed last. A row whose memory has not changed keeps its copy, and only a changed or a new one is copied. Entries point to these copies.
- "Not changed" compares the row bit by bit. The kept copy holds the same strings, lists and details, so none of their addresses can belong to something else.
- Rows are kept only for what is really laid out. The caches of settled turns look for a match first, as conversations often start with the same sequence numbers and would take each other's place.
- Settled turns are laid out over the timeline's own rows and get their copies afterwards, so a folded turn holds only what it shows.
- The test counts copied rows, one for each piece, and the bytes for each step before it. It measures no time.

## Alternatives considered

- **A group that keeps its slice until one of its rows changes**: the group the agent works on changes with every piece of a thought or of a command's output, and it is the long one.
- **Reusing the rows' digest from the cache**: it says that something changed and not what.

## Consequences

- `Entry.Row` and `PhoneEntry.Row` are nil in entries that show no single row, such as a group. Readers look at `Kind` first.
- The rows of an entry are shared between projections and must not be changed.
- A piece still walks the steps of its turn once to compare them, about 20 microseconds for 300, and allocates one pointer for each.
- The open list of steps on the phone still copies the rows of its turn with each piece.
