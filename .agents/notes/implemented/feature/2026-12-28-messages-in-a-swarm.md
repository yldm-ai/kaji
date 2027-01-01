# Agent Note: Messages in a swarm

Status: implemented

## Problem

The workers of a swarm worked without knowing of each other. A worker that changed an interface could not tell the one that used it, and could ask its lead only on the lead's own computer. The user could write to one worker by opening its session, and to all of them not at all.

## Decision

- The tool `message_swarm` is offered to a lead and to its workers. A message goes to tasks by their titles, to `lead` or to `all` other workers. The instructions of a worker name the parts that are at work or waiting as it starts, and an unknown name is answered with the names there are.
- A running worker takes the message into its turn where its agent can do that, and gets it after the turn otherwise. No turn is interrupted. A task that waits gets it with its assignment, which is read again as the worker starts. A task that is done takes no message, since nobody works on it any more.
- The user writes from the swarm panel of the desktop app, from the sheet of a phone or with `kaji swarm tell`, through `swarm.message.request`. The message starts with who speaks only where nothing else tells it. A message to all does not take the sessions over: they still stop with their lead.
- The reader that the user chose stays chosen when its task is done while the user writes. The daemon then refuses the message, the app says why and keeps the text. It never goes to all workers instead: what is meant for one, such as to drop its branch, harms the others.
- The panel shows the last messages, and the swarm log has all of them, each up to 1000 characters.
- A worker on another host has no connection to the host of its lead. Its own daemon keeps what it says, and the host of the lead, which waits for the end of the worker anyway, asks for it in the same request (`swarmHeard` in `wait_for_finish`). It names the last message it has, so none is lost when an answer is, and none is delivered twice after a restart. A label on the worker tells its daemon that the other side asks, and without it the tool is not offered.

## Alternatives considered

- A board that every worker reads, as in alma: a worker would have to look at it, and the agents that can take a message during a turn do not need to.
- A limit on the number of messages: the budget of the swarm already ends a conversation that goes in circles.
- A graph of who wrote to whom: the list says the same with fewer words.

## Consequences

- A worker whose agent takes nothing in during a turn reads a message only after its part is finished, and then goes on with it.
- Messages a worker on another host has sent are lost when its daemon restarts before the lead's host fetched them.
- An older daemon on either side has no messages from workers on other hosts. Those to them arrive.

## Verification

- `TestSwarmMessageKeepsItsReader` in `apps/internal/ui/workspace`, `TestSwarmMembersTalk` in `packages/daemon/agents/mcp`, `TestAWorkerOnAnotherHostSpeaksInItsSwarm` and `TestWhatAWorkerSaysWaitsForItsSwarm` in `packages/daemon/agents/session`, `TestSwarmStatusAndEventsCommands` in `apps/cli`, and the scenarios `TestKajiSwarmPanel` and `TestKajiPhoneSwarm`.
- Not tried: a swarm of real agents over two real computers.
