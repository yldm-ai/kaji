# Agent Note: Who a bot works for everywhere

Status: implemented

## Problem

Who can ask answered one question, whether a bot listens to a person, and with it a second one that nobody was asked: how far the bot goes for them. A colleague whom the owner let ask in Telegram could write to the bot alone and have it read any conversation of the owner, list all projects and start work in them, because only groups and connectors were kept to a project (see [A group stays in its project](../feature/2026-12-28-a-group-stays-in-its-project.md) and [A connector has a project](../feature/2026-12-28-a-connector-has-a-project.md)). Kaji's tools that only read run without a question, so nothing showed it. `/threads` and `/continue` were not the way in: they know only the sessions of the same chat.

Alma had the same confusion of two permissions in its `/continue` and wrote it down in its postmortem 776.

## Decision

- A rule under Who can ask that names somebody who can be alone with the bot has a reach: `all` or `chat`. With `chat` the session of that person is marked and held exactly as one of a group: the project of the chat or the bot's own folder, and only the tools in `groupChatTools`. With `all` it works as before. In a group nobody has more than the group.
- The first person of a bot gets `all`, everybody after gets `chat`. The first one is nearly always the owner, who has just made the bot in Telegram and lets themself in. The switch beside each person shows and changes it, and `kaji bots access add --reach` says it in the terminal. The first is counted over all services of a bot, so a colleague who is the first one in Discord does not count as the owner.
- **Nobody moves up.** The reach is saved with the rule and never worked out from the order. `Bot.HadPerson` keeps that a bot had its first person, also after every rule is gone, so removing that rule or adding it again gives nobody everything: the owner turns the switch on. A rule that is saved with another name starts in its chat. A rule for everybody never has the reach, and a chat of a plugin gets it only by the switch, as the plugin alone says who writes there.
- Rules from before get their reach once when the daemon starts. The only person of a bot keeps everything. Of several, the oldest keeps it if they may also decide in the chat, which only an owner does for themself; otherwise nobody does until the switch is on.
- The mark is set again with each message, so a change counts from the next message on, also in a conversation that is open.
- The same counts for direct messages of the Slack app. A rule for everybody never reaches everything.
- When a worker for another project is refused, the owner gets the alert that groups have, with the name of the person.

## Alternatives considered

- To let whoever may approve in chats reach everything: one switch less. An approval shows what it allows and holds once, while this is standing access without a question.
- To keep everybody in their chat until the owner says otherwise: the safest start. Every bot that its owner alone uses would stop working on their projects, for a colleague who does not exist.
- To demand the ID of the service, as for approvals: a name can change hands. The owner who let themself in as `@name` would be locked out without a word, and a person whose name was taken over can already ask.

## Consequences

- **A second person who had a bot work in all projects no longer can until the owner turns the switch on.** The answer of the bot, the alert and the release note say so.
- An owner who uses one bot from two services turns the switch on for the second, and does so again after removing and adding their own rule.
- What the bot keeps in its memory and items is still read in all its conversations, and a bot with full access still has a shell that reaches further than Kaji's tools. Both are as in the note on groups.

## Every local address of a started agent

The second half of Alma's postmortem was a local port that trusted whoever reached it. Kaji was looked through for the same: `/mcp/sessions` and the servers with a sign-in take only the token of a session, the tools of plugins have a random address for each session, a terminal reports with its own token, the workers of agents and terminals listen on a socket that only the user can open, the folder pages and the proxy of the browser have a random token or password, and a sign-in compares its state. The socket of a terminal had left its mode to the umask, which some systems open to the user's group, and sets it now. Only the owner's own access needs no credential on the same computer, which is decided in [Who a daemon takes for its owner](../architecture/2026-12-26-who-a-daemon-takes-for-its-owner.md).

## Verification

- `packages/daemon/bots/reach_test.go` has two people write to a bot alone through the local server that answers as Telegram, and to the Slack app: workers in another project, the alert, `/threads` and `/continue` with the other's conversation, and the switch while a conversation is open. It also settles rules from before, removes the first person, lets others in after them, and gives a rule another name.
- `TestLocalAddressesNeedTheirCredential` calls each address of a started agent without a credential and with that of another session.
- `TestWorkerSocketIsForItsUser` looks at the mode of a terminal's socket under an open umask.
- `TestKajiAcceptBots` turns the switch on for a second person.
- No account of a chat service was used.
