# Agent Note: JSON in a longer code fence is found again

Status: implemented

## Problem

An answer with structured output may put its JSON in a code fence. The pattern `` ```(?:json)?[ \t]*\n `` was replaced by a scan of the text for speed (#416 in the daemon, #420 in the CLI). After a place that did not open a fence the scan went on three characters further, where the pattern had tried the next one. A fence of four or more backticks opens at its second one, so it was stepped over. The fallback, which takes the first balanced object or array, hid that for most answers, but not when a bracket stood in the text before (`As in [1]:` gave `[1]`), and not for a value that is no object or array.

## Decision

Both scans go on one character further. Everything else stays, and so does the speed: a text has few places with three backticks.

## Alternatives considered

- The pattern again: it costs what the scan was written to save.
- Counting the backticks of the opening fence and looking for as many at the end: more than the pattern did, and a model that closes with fewer would lose its answer.

## Consequences

Sessions with `--output-schema`, and the titles, commit messages and suggestions the daemon asks a model for, read an answer in a longer fence as they did before the scan.

## Verification

`TestExtractJSON` in both packages has the longer fence and fails without the change. The scan of the CLI was compared with the old pattern on generated texts.
