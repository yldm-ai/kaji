# Agent Note: A compaction the agent does by itself shows in the chat

Status: implemented

## Problem

Claude Code and Codex compact their context by themselves in the middle of a long turn, once the window is almost full. Both say so in their stream, and Kaji dropped it. The agent then went on from a summary, had forgotten details the user had given, and nothing in the chat explained why. Kaji showed only the compactions it had asked for. For Pi and Muse a line said that a compaction began, and nothing said how it ended.

## Decision

A provider that hears of such a compaction reports it to the turn's sink, which records the row that Kaji's own compactions have, marked as automatic and with the tokens before and after where the agent reports them. It counts among the compactions of the session. The row stays in sight when the turn is folded.

Codex can report one compaction twice, by an item and by `thread/compacted`. The way the first one came in is the one that counts. A compaction inside a sub-agent of Claude Code is not one of the conversation and is left out.

An agent worker passes the compaction on as an event of its own. The version of the messages between daemon and worker stays, since a daemon always knows the events of the workers it finds. A daemon that takes up a turn after a restart hears of the compaction again and takes over the row that is there.

## Alternatives considered

- **A notice**: a line of text does not say how much was dropped, does not count, and looks like any other message. Pi and Muse had one at the beginning, since a compaction can take a minute in which nothing else moves. It stayed above the finished row, so the row itself now begins with the compaction (2026-12-28-a-compaction-has-one-row).
- **Tell it from a falling context gauge**: the gauge also falls after a rewind and with a change of the model.

## Consequences

Other agents that compact without saying so in their protocol, among them those that Kaji reaches over ACP, still do it unseen.
