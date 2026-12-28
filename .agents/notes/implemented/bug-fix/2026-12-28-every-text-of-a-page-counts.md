# Agent Note: Every text of a page of the timeline counts

Status: implemented

## Problem

A page of the timeline is cut to a budget because it travels as one message. Before the rows are measured exactly, `timelineRowMaxJSONBytes` adds up the most each of them can take, and a page whose sum fits is sent as it is. The sum left out `chatAnswer` and `compaction.neverReopens`, so many rows with a long command that somebody allowed in a chat could make a page larger than the budget.

## Decision

- The sum counts both fields.
- `TestRowBoundCountsEveryText` fills every field of `TimelineItem` by reflection with the characters that take the most room in JSON and compares the sum with the real size. A new field that the sum does not know fails there, unless rows with it are measured exactly.

## Alternatives considered

- **Always measure exactly.** It was slower for every page, and nearly all pages fit.

## Consequences

Pages without these fields are cut where they were. Single rows were already bounded, see [every text of a timeline row is bounded](2026-12-28-every-text-of-a-row-is-bounded.md).

## Verification

The test fails for both fields without the change.
