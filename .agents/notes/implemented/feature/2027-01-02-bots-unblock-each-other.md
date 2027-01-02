# Agent Note: Bots unblock each other, and Team keeps them apart from projects

Status: implemented

## Problem

A bot that was blocked had one way on: `bot_ask_owner`. It could write to another bot with `bot_message_bot`, but got an answer only when that came within 90 seconds, in the same turn. A later answer stayed in the other bot's conversation, and the item that was blocked knew nothing of the question. Only the primary bot's prompt named the tool. So everything that blocked a bot ended with the owner, also what another bot knew.

On the phone, Team was one list with the cards of all projects above the bots. With a dozen projects the bots were several screens down, and the search found bots only.

## Decision

- **`bot_message_bot` takes the `itemId` of the caller's blocked item.** The item gets the status `waiting` and `BotItem.help`: who was asked, in which session, and which session waits. The caller ends its turn.
- **The answer comes back as a message to the session that asked**, when the asked bot's turn has ended (`help.go`). The item is in progress again and keeps question and answer as comments. That there is no answer, because the bot failed, was stopped or is gone, is told in the same way, so the caller can ask somebody else.
- **The owner gets the item when the session that asked cannot go on**: it was stopped, archived or deleted. The answer stays in the comments.
- **An answer approves nothing.** The message and the prompt say so. Decisions, approvals and sign-ins still go to the owner.
- **Questions have an end.** Three about one item, and three bots that wait for each other in a row, which also ends a circle. Then the tool refers to `bot_ask_owner`.
- **A bot that asked a further one has not answered yet.** Its turn end counts only once it waits for nobody. A worker that asked keeps its item in the same way.
- **Each question gets a session of its own**, so the end of its first turn is the answer and not that of something else the bot was told. Otherwise it is a message between bots as [bots of the owner reach each other](../bug-fix/2027-01-02-bots-of-the-owner-reach-each-other.md) has it.
- **The daemon keeps what is open in the item**, and looks at it again when it starts. A bot whose turn the restart cut goes on with it by itself, so it has not answered yet: until then its session looks idle, and only `GoesOn` of the session manager tells it from one that is done. The caller hears that there is no answer only if that turn cannot start. The items of workers follow the same rule.
- **Sessions that answer a chat service or an event cannot attach an item**: they answer once, and a later message would reach nobody.
- **All bots are told about it** in their prompt.
- **Team on the phone has two segments, Bots and Projects.** Bots come first, because Workspaces shows every project as well. The choice is remembered. `Bot.waitingOn` lets a row say whom the bot waits for.

## Alternatives considered

- **Wait longer in the tool call**: nothing new to store. The turn of the blocked bot would stay open, an agent ends a tool call that takes minutes, and a restart loses the question.
- **The finish subscription that sessions have for their children** (`NotifyOnFinish`): it wakes the caller too. It knows no item, tells of a turn that only asked a further bot as if it were the answer, and has no limit for two bots that ask each other.
- **A group chat for each blocked item**: bots can talk there already. Every question would leave a group behind, and its turns are not bound to an item.
- **Have the daemon send every blocked item to another bot by itself**: nobody would have to ask. It costs turns for what only the owner can decide, and the daemon cannot tell which bot would know.
- **Filters or folded sections in one Team list**: smaller change. Two kinds of rows with different searches and different buttons would still share one page.

## Consequences

- A bot with more rights can be asked by one with fewer, as before. What it may do for the other follows the rules of `MessageBot`.
- While the asked bot waits for a permission, the item waits too. The permission is shown to the owner as always.
- A question costs a turn of the asked bot and one of the caller.
- Older apps show a waiting item with its reason and do not know whom it waits for.

## Verification

`help_test.go` in `packages/daemon/automation/bots` has the answer, a row of three bots, the limits, a session that is gone, a worker, and a restart after and during the turn that answers. `TestTeamKeepsProjectsAndBotsApart` and `TestTeamSaysWhatABlockedBotWaitsFor` cover the phone. The page was tried in the iOS simulator against `kaji demo`.
