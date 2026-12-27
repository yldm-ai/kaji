# Agent Note: Agents in terminals keep the computer awake

Status: implemented

## Problem

With "While sessions run", the default, Kaji keeps the computer awake for sessions, schedule runs and workflow runs. An agent that somebody starts in one of Kaji's terminals was not counted, so the computer could go to sleep in the middle of its work. Kaji knew better: with the terminal agent hooks on, the agent reports when it works, and the terminal shows it.

## Decision

A terminal whose agent reports that it works holds the computer awake in the same way as a session. An agent that waits for the user, or whose turn is over, holds nothing. The terminal's current state decides, not the order in which its updates arrive.

An agent that crashed or was killed runs no hook for the end of its turn. Its terminal went on showing work until it was closed, which would now also keep the computer awake. The shell's own mark for the end of a command ends such work.

## Alternatives considered

- **Hold for every terminal in which a command runs**: this would need no hooks. A server, a log or an editor that is left open would keep the computer awake for days.
- **Look for the processes of known agents**: this would also need no hooks. An agent that waits at its prompt is the same process as one that works.
- **Let the work of a terminal end after some hours without a report**: it would also help with a shell that gives no marks. A long command inside a turn reports nothing either.

## Consequences

Without the terminal agent hooks nothing changes. In a shell without Kaji's marks, such as plain `sh`, an agent that was killed holds the computer awake until the terminal is closed or the next agent in it reports.

## Verification required

`TestAgentsInTerminalsKeepTheComputerAwake` reports states from a real terminal of a daemon with a replaced sleep lock: at the prompt, at work, waiting for the user, at work again, done, and closed while at work. `TestManagerActivityEnvAndReports` ends the work of an agent that was killed.
