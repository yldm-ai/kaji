# Agent Note: Find looks through the whole conversation

Status: implemented

## Problem

A long conversation is loaded from its end, and find looked only at what was loaded. A word from the start of the conversation was "0/0", with nothing to say that not all of it had been searched.

## Decision

While find has a query that nothing loaded matches, the app reads the pages before, one after the other, until something matches or the conversation begins. It starts once the typing pauses for 0.4 seconds. On the phone a spinner stands in place of the count meanwhile.

The host looks for the text since (bug-fix/2026-12-27-find-reaches-turns-that-are-not-loaded.md), so the app reads one page after the other only from a host that cannot.

## Alternatives considered

- **Load everything when find opens**: long sessions have many thousands of rows, and most searches are for something recent.
- **Search on the computer**: search across sessions does that. In the conversation the match has to be on screen, so its page is loaded anyway.

## Consequences

With a match in what is loaded, older matches are not counted until the reader scrolls there. A page that fails to load ends the search until the query changes.

## Verification required

`TestFindReadsBackToAnOlderMessage`.
