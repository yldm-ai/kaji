# Agent Note: Pi Shows Its Choices

Status: implemented

## Problem

An extension of Pi or OMP can ask the user to pick one of several choices (`extension_ui_request` with the method `select`). Kaji showed this as a permission with allow and deny, without the choices, and answered with the first one when the user allowed it. Extensions guard commands this way, and the first choice can be the widest, such as "Allow for the session". In full access, and when nobody could be asked, the first choice was taken without any question.

A message that somebody forwards in Feishu, Lark or DingTalk looks like one that they wrote, so a forwarded answer to a request in a chat counts as theirs. The owner was not told.

## Decision

- Choices are asked as a question with exactly these options and no answer in own words. Only the picked option goes back to Pi. A question that is dismissed, runs out of time, has nobody to answer it, or has a choice that Kaji cannot read is cancelled, which Pi takes as no choice.
- This also holds in full access. The mode allows what the agent asks leave for, but a choice between several things is the user's. Such work often runs with nobody there, as on a schedule, so there the question ends after five minutes and the agent goes on without the choice. In the other modes it waits as a permission does.
- Pi goes on by itself after the time that a request names, so Kaji takes the request away then.
- `SessionQuestionRequest.Open` is new and stays in the daemon. A provider sets it when no answer lets the agent do more, and a chat takes answers to no other question. Choices of Pi do not have it, and neither has the question with which Codex asks for leave to call the tool of a server.
- Below the switch that lets a person approve in chats stands one sentence for Feishu, Lark and DingTalk. The event `im.message.receive_v1` of Feishu has no field for a forwarded message, and the message of DingTalk's stream SDK has none either. Several messages forwarded together have a type of their own in Feishu, which Kaji does not read as text.

## Alternatives considered

- Allow and deny as before, with the first option that says "once" or "deny": the words are up to each extension.
- Turning approvals off for Feishu and DingTalk: the forwarding person still has to be the permitted one and to know the code, so the owner can weigh it.

## Consequences

- In full access a guard of an extension that offers choices now waits for the user, at most five minutes.
- Requests of a provider that does not set `Open` are answered in Kaji only.

## Verification

- `packages/daemon/agents/providers/pi_choice_test.go`: every way to pick and not to pick, and a turn in full access with nobody there, which goes on. The first fails with the code before.
- `TestOnlyKajiDecides` has a choice that grants something, and `TestKajiAcceptBots` the sentence for Feishu and none for Telegram.
- Pi itself was not run.
