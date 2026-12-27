# Agent Note: Rows fit a narrow conversation

Status: implemented

## Problem

Kaji Desktop keeps the conversation beside the file, the review or the browser that is open, so it is often only 280 to 400 points wide. Several rows had one line of text that could not get smaller: the title of a tool from an MCP server, a to-do, the line of a folded turn, the notices of a limit, of a retry and of a backup model, the divider of a reached goal, and the model and tokens under a reply. The conversation cut them off at its edge, a centered notice even at both, together with its icon.

## Decision

- **What a row says wraps, what names something shortens.** Notices, to-dos, the goal and the numbers under a reply go on in the next line; the title of a tool, the speaker and the line of a folded turn end with an ellipsis.
- **Only code scrolls sideways**, as before.
- **One test holds every kind of row**: it gives each one long texts at a width of 250 points, in Kaji Desktop and in Kaji Studio, and looks for anything that reaches over the edge. A new kind of row belongs into its list.

## Alternatives considered

- **A wider smallest width for the conversation**: the window would then not fit half of a laptop's screen, and other languages have longer words anyway.

## Consequences

A long notice takes more than one line beside an open tool.

## Verification

`narrow_rows_test.go` in `apps/kaji/internal/ui/workspace` and the scenario `TestKajiChatBesideTools`, which looks at the request to allow a command, the waiting messages, the composer and the transcript in a window of 1280 by 820 points and in the smallest one.
