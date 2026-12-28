# Agent Note: A file is on screen while the agent writes it

Status: implemented

## Problem

A model can take a minute or more to write a long file. Claude Code runs the call only once the model has written all of it, and Kaji showed the call only then. Until then the conversation stood still and looked stuck, although the text was already arriving in the stream Kaji reads.

## Decision

- **The call's row opens with the first text**, with the path of the file, the number of lines so far and the last twelve lines. When the call is complete, the usual row with the usual difference takes their place.
- **Claude Code's `Write` and `Edit`.** Their input comes as `input_json_delta` events, which hold pieces of JSON that can end anywhere. `partialWrite` reads the path and the text out of the unfinished JSON. It does so at most five times a second for each call.
- **Only the end of the text goes to the clients**: twelve lines and at most 2400 bytes with each step, so a long file does not cost more with each line. `ToolCallDetail.writing` carries it. An older app ignores the field and shows a running call.
- **The database never holds unfinished text.** It has the row with the path, and the complete call replaces it. After a restart of the daemon the worker sends the turn again and the text is built anew.
- **Secrets are masked** the same way as in a reply that is being written, also when one is spread over two pieces.
- **A call the model never finishes** ends as canceled and without text.

## Other agents

- **Codex** (looked at with 0.180) can report a patch while it is written, as `item/fileChange/patchUpdated`. It sends that only with its feature `apply_patch_streaming_events`, which Codex marks as under development and has off. Kaji does not turn on unfinished features of an agent; the row stays as it is until Codex has it on by itself.
- **Agents that speak ACP** were not tested. The protocol has updates of a running call, but nothing says that an agent sends one before the file is written.

## Alternatives considered

- **The whole text with each step**: a file of 2000 lines would be sent again and again, also to phones.
- **A difference while the file is written**: `Edit` names the old text before the new one, but a difference to a text that is not complete marks everything that has not come yet as removed.

## Consequences

- The workers of the daemon have one more kind of event, `toolInput`. A daemon that does not know it skips it.

## Verification

`TestPartialWrite` and `TestClaudeFileIsShownAsItIsWritten` read input that is cut at any place. `TestFileIsShownWhileTheModelWritesIt`, `TestWrittenFileMasksSecrets`, `TestCallTheModelNeverFinishedHasNoText` and `TestWrittenFileSurvivesARestart` cover the row in the daemon, `TestFileBeingWrittenReachesTheTurn` the way through the worker, and `TestKajiClaudeLiveFile` the row on a computer and on a phone.
