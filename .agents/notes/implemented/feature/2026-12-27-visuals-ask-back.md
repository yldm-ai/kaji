# Agent Note: Visuals ask back

Status: implemented

## Problem

A visual an agent shows with `render_visual` could only be looked at. A page that offers choices, such as "compare only these two", had no way to pass one on, and the user typed it again.

## Decision

- The page's script gets `kaji.prompt(words)`. It works after a press only, as the browser reports it.
- The words go into the message box of the conversation the visual stands in, below what is written there, and not twice. The expanded view closes, and the message box takes the keyboard.
- The user sends them. The page is written by a model and may carry text from elsewhere, so it must not start a turn, which costs money and runs tools. Its own scripts can post the same message without a press; all they reach is an unsent draft.
- Words are cut at 4000 characters.
- `render_visual` and Kaji's skill tell agents about it.

alma (`desktop-native/internal/app/bp_genui_widget.go`) sends such words at once.

## Verification

- `TestVisualWordsWaitInTheComposer` in the app's state and the scenario `TestKajiVisualRepliesVisualAcceptance`.
