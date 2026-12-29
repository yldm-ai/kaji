# Agent Note: Slow status reads are polled less often

Status: implemented

## Problem

A workspace whose tree cannot be watched is polled every 5 seconds. On macOS a watch opens every file of the tree, so a daemon has room for about ten checkouts of Kaji's own repository, and every further one is polled. One poll starts git several times. On a build computer with 32 live workspaces and 56,000 open files, starting one process took 130 ms of processor time instead of 2 ms, and the daemon used two to four processors without a client. The computer became too slow to change the version of its daemon in time.

## Decision

The watcher notes how long the last read of a root took and waits at least twenty times as long before the next periodic one, up to a minute (`watchedRoot.rescanAfter`). The periodic reads of one root therefore take at most a twentieth of the time. A read of 250 ms or less keeps the 5 seconds.

The time of a read includes the question to the forge about a pull request, which takes seconds on any computer. The interval is set before a read from the one before it, so after a single slow read the next, quick one brings the time forward again (`workspaceWatcher.read`). Without this, a workspace that is polled went unread for up to a minute after every such question.

Events of the watched roots and the reads that a client asks for are not delayed.

## Alternatives considered

- **A longer fixed interval**: computers that read a checkout in 50 ms would show changes late for no gain.
- **Polling only the workspaces that a client shows**: automations and the control center also react to the status of workspaces that nobody looks at.
- **A higher limit of watched files**: every open file makes each start of a process slower, which is half of the problem.
- **FSEvents instead of kqueue on macOS**: it needs no open file and would end the polls there. It replaces the watcher with a binding to a system library and is a change of its own (issue 1729).

## Consequences

On a slow computer a change in a workspace that is not watched shows up to a minute later, unless a client asks for the status.

## Verification

- `TestSlowReadsAreMadeLessOften`, `TestAQuickReadBringsTheNextOneForward`
