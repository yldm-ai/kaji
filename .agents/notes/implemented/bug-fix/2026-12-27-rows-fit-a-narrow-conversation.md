# Agent Note: Rows fit a narrow conversation

Status: implemented

## Problem

Kaji Desktop keeps the conversation beside the file, the review or the browser that is open, so it is often only 280 to 400 points wide. Several rows had one line of text that could not get smaller: the title of a tool from an MCP server, a to-do, the line of a folded turn, the notices of a limit, of a retry and of a backup model, the divider of a reached goal, and the model and tokens under a reply. The conversation cut them off at its edge, a centered notice even at both, together with its icon. The cards above the composer had the same fault: a plan, a question and the offer to start fresh kept their buttons in one row, so in a narrow conversation the button to refuse, or to put a question aside, lay outside of it.

## Decision

- **What a row says wraps, what names something shortens.** Notices, to-dos, the goal and the numbers under a reply go on in the next line; the title of a tool, the speaker and the line of a folded turn end with an ellipsis.
- **Only code scrolls sideways**, as before.
- **The buttons of a card wrap**, and one whose text is wider than the conversation ends with an ellipsis. What "always allow" covers then stands in its tip.
- **What a tool works on gives way before its name**, so a row never says "Se…" beside a path.
- **The chip of the composer shows only the mark of the provider** once there is no room for a letter of the model.
- **The tab of the shown conversation stays in sight** when a tool that opens takes room from the strip, and the strips over a second conversation and a side chat are as high as the tabs beside them.
- **One test holds every kind of row, another every card**: they give each one long texts at a width of 250 points, in Kaji Desktop and the rows in Kaji Studio too, and look for anything that reaches over the edge. A new kind of row or card belongs into these lists.

## Alternatives considered

- **A wider smallest width for the conversation**: the window would then not fit half of a laptop's screen, and other languages have longer words anyway.

## Consequences

A long notice takes more than one line beside an open tool.

## Verification

`narrow_rows_test.go` in `apps/kaji/internal/ui/workspace`, `narrow_cards_test.go` in `apps/kaji/internal/ui/desktop/workspace` and the scenario `TestKajiChatBesideTools`, which looks at the request to allow a command, the waiting messages, the composer and the transcript in a window of 1280 by 820 points and in the smallest one.
