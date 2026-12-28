# Agent Note: Every text of a timeline row is bounded

Status: implemented

## Problem

A timeline row is cut to a budget before it is stored, sent or fetched, because one page travels as one message and the daemon closes a connection whose buffer is full. The size used to be measured on the row's JSON. The faster version adds up the fields by name, and fields that it does not know weigh nothing: `chatAnswer`, `interrupted`, `compaction.neverReopens`, `detail.writing.tail` and the IDs of a tool call's pictures were kept at any length. The first can be long in practice, since its subject is the command that somebody allowed in a chat.

## Decision

- The missing fields are measured. A long text that the direct cut does not touch sends the row through the cut of its JSON, which treats every field.
- `TestBoundTimelineItemCutsEveryText` finds every place for text in `TimelineItem` by reflection, puts a text over the budget there and asks for a row within the budget. A new field that `timeline_bound.go` does not know fails there.

## Alternatives considered

- **Measure by reflection.** Nothing could be forgotten, but every row that is stored or sent would pay for it, and the direct sum was written to avoid that cost.
- **Cut each of the five fields in the direct path too.** Rows with such texts are rare, and the general cut is already right for them.

## Consequences

Rows that fit are not changed, and measuring them still allocates nothing.

## Verification

The test fails for the five fields without the change.
