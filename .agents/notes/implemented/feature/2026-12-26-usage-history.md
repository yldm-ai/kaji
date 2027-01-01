# Agent Note: Every turn is recorded in a usage history

Status: implemented

## Problem

A session keeps only the token counts of its last turn. The usage page added those up and called them totals, and nothing could say what a day, a model or a project had used. Deleting a session took its numbers along.

## Decision

The daemon writes one row to `usage_records` when a turn or a compaction settles: tokens as `protocol.SessionUsage` defines them, the turn's own cost, and the provider, model and project. `usage.history` sums the rows over periods, `kaji usage history` and the Usage window's History tab show them, and the token totals of `usage.snapshot` come from them.

- **Keyed by turn**: a turn that settles twice counts once.
- **Stopped and failed turns count** with what they last reported, since the requests were made.
- **A turn that outlives its daemon keeps its cost**: the cost counter of a provider goes on over turns, and the worker tells the next daemon the running turn's usage again from its start. So the session keeps where the counter stood when the turn began (`SessionSnapshot.CostBeforeTurn`), and the next daemon counts from there. Counting from the newest saved value took the first, smaller one for a counter that had restarted, and added everything the session had ever cost to that one turn: to the history, to its limits, and to the budget of the day. That budget keeps what the previous daemon counted already, so only what goes beyond the saved value is added to it. A saved value that is still the one from before the turn counts as nothing, since the counter of some providers starts again with their process and would stay below it.
- **A resumed Claude Code process counts on from a saved cost**: each process writes a `cost-state` line into the transcript when it ends, and the next one that resumes or forks the conversation starts its counter there (seen with 2.1.358). The session's counter holds that part already, so `claudeCost` takes the last saved state off. A process that tells less than was saved counted from zero and is added as it is. Reading `lastCost` of `~/.claude.json` was rejected, as it holds only the last session of a folder.
- **No reference to the session, workspace or project**: the rows outlive all three, so the project's name is stored with them.
- **The client sends where the periods begin**: only it knows its user's time zone and its changes to summer time, so the daemon never works out a day.

## Alternatives considered

- **Sum the timeline's `turnUsage`**: it goes away with the session, is read from JSON, and holds the counts from before the providers were corrected.
- **Fill the table from existing sessions**: their tokens are those counts, and their cost has no date. The history says since when it records instead.
- **Have the worker leave out the usage it told before**: it does not know what the daemon that is gone had saved, and workers of older versions go on for days.
- **Send a time zone name**: Go on iOS and Android cannot tell the name of the local zone.

## Consequences

- Cached input is a figure of its own and is left out of the bars and of "Tokens", since it would dwarf everything else at a tenth of the price or less.
- The token totals start at zero with the update. Recorded spend still comes from the sessions, as before, and carries the same mark (`UsageSnapshot.CostUnknown`) when a session had turns whose cost is not known. A provider that tells its own spend, such as Cursor, knows all of it.
- Agents that report no cost show none; Kaji does not estimate it from the tokens. A day, model or project with such a turn says that its cost is not known, or that it was at least the sum of the others (`UsageHistoryRow.CostUnknown`). Turns recorded before 2026-12-28 count as known.
- The phone shows the same history in cards, as its page has no room for the table: tokens and turns stand under a name, the cost beside it.
- Requests Kaji makes outside a turn, such as titles and commit messages, are not recorded.
- One row per turn is kept for good, about a hundred bytes.

## Verification

`TestTurnsAreRecordedInTheUsageHistory` covers a running cost counter, a stopped turn and a deleted session. `TestKajiUsageHistory` runs a turn and opens the tab. `TestKajiUsageHistoryPhone` opens it on a phone. `TestKajiUsageCostNotKnown` and `TestRecordedCostSaysWhenSomeIsNotKnown` cover the recorded spend. `TestUsageHistory` covers the edges of periods and a turn saved twice. `TestCostOfATurnThatOutlivesItsDaemon` replays a turn to a second daemon, and `TestARestartedCounterReachesTheBudgetAfterAReattach` one whose counter started again.
