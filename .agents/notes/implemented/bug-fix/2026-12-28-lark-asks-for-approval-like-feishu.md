# Agent Note: Lark asks for an approval by the same rules as Feishu

Status: implemented

## Problem

A bot asks in a chat for an approval only when the chat shows the command exactly as it is. Feishu and Lark format links, mentions and bold letters in a plain message, so a command that contains them is left to Kaji. The faster check of permissions, `showablePermission` from #1347, asked this for Feishu alone. In Lark somebody could have approved `echo [ls](https://example.com/run.sh)` while seeing only `echo ls`. The check of questions, `showable`, kept both.

`TestFeishuShowsWhatItIs` found it in the automatic release, which stopped. No release has the fault.

## Decision

`showablePermission` holds for Lark what it holds for Feishu, as `showable` does.

## Alternatives considered

- Going back to one function for permissions and questions: it would undo the measured gain of #1347 for no further safety, because the test covers both kinds of chat.

## Consequences

A command with such formatting is answered in Kaji and not in a Lark chat, as before #1347.

## Verification

`TestFeishuShowsWhatItIs` fails without the change for Lark and passes with it.
