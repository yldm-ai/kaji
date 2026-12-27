# Agent Note: A long task list scrolls in its panel

Status: implemented

## Problem

On the desktop the tasks an agent wrote down open in a panel above the message box. It was as tall as its rows, so a list of a hundred tasks pushed the conversation and the message box out of the window, and the later tasks could not be reached. Every other panel there has a limit.

## Decision

The rows scroll in at most 240 points, as those of the sub-agents and the swarms do. A short list is as tall as before.

## Alternatives considered

- **A share of the window's height**: the panels beside it have a fixed limit, and one that differs would jump when the user goes from one to the other.
- **Build only the rows near the view**: a hundred rows of one icon and one text are cheap, and the list opens on a press.

## Consequences

The panel starts at the first task, also when the agent is at work on one further down. The phone lists the tasks in the conversation, which scrolls, and needs no limit.

## Verification

`TestManyTasksScrollInTheirPanel` opens three and a hundred tasks and scrolls to the last one.
