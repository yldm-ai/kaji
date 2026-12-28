# Agent Note: The primary bot starts with an agent of the host

Status: implemented

## Problem

Every new conversation goes to the primary bot, and the first client that connects has the daemon make that bot. It got the daemon's default provider, Claude Code, without a look at what the host has. On a computer without Claude Code each new task was therefore handed to an agent that is not there, on the phone as well. The first-run guide compared the agent the user chose with Home's configuration, which now followed the bot, so "Finish" stayed disabled for every other agent. A project with an agent of its own lost it to the bot in the same way, and the phone dropped an agent picked for a task when its new-conversation page opened again.

The next save of any host setting then cleared the primary bot, because a client sends the settings as it read them before the host made the bot. The client that connected after that had a second bot named Kaji made.

## Decision

- The daemon gives the primary bot the agent the host starts new work with: that of the session preferences while it is ready, else the first one that is ready and not the demo. Only without any it falls back to the configured default.
- Such a bot carries `defaultAgent` until somebody changes its provider or model. While it does, it follows the agent and the model chosen in the guide (`SessionPreferenceChange.Default`), and it moves to one that is ready when its own is not on the host. Using another agent for one session does not move it, because a new provider also starts a new home conversation.
- A choice in the guide waits for a bot that is being made, so it is not lost when both happen at once.
- A client that lists the bots applies the changes the host pushed since over that list, as it does for bot items. Before, the list from before the guide's choice could land last, and new sessions went on with the old agent until the next refresh.
- The guide shows and checks the host's preference and no longer Home's configuration, so it can be finished also when the user has given the bot another agent.
- The agent of a project goes before that of the primary bot, who still gets the conversation. A bot picked for the task in place of the primary one brings its own agent.
- A new workspace whose request names an agent runs on it, with the bot as the recipient.
- A workspace opened without a session shows the agent its first session runs on, that of the bot or of the project, instead of the one of the session looked at before.
- Saving the settings leaves the primary bot alone, which has a request of its own.
- The phone's page sets Home up for a bot only when the recipient changes, so an agent picked for the task stays.
- A daemon that closes waits for the bot it is making and makes none after that, so nothing is written once the store is closed.
- The rows of new tasks compare the recipient of a task as well, so a change of the bot alone is drawn.

Whether an agent is ready is read from the ordinary status of the provider. Nothing here looks at sign-in by itself.

## Alternatives considered

- Resolving the agent in the clients while the bot names one that is missing. Every client, the command line and the schedules would need the same rule, and the bot's own page would still show the wrong agent.
- Having the bot follow every change of the session preferences. Each task sent with another agent would then replace the bot's home conversation.

## Consequences

- A primary bot made before this change has no mark, so it keeps its provider until the user changes it.
- When the agent of a marked bot goes missing and another is ready, the bot stays with the new one after the first returns, unless the guide chooses again.

## Verification

- `packages/daemon/bots/bots_test.go`: an agent chosen while the bot is made.
- `apps/kaji/internal/state/bots_items_after_test.go`: a refresh that listed the bots before a change.
- `packages/daemon/server/start_agent_test.go`: a host without Claude Code, an agent installed later, the guide, one session on another agent, a bot with an agent of its own, and settings saved from before the bot was made.
- `apps/kaji/internal/state/home_dispatch_test.go`, `apps/kaji/internal/ui/mobile/pages/host_test.go`: the project's agent on Home and the picked agent on the phone.
- Scenarios `TestKajiHomeSetsUpAnAgent`, `TestKajiFirstRun*`, `TestKajiProjectAgent`, `TestKajiNewSessionUnify` and `TestKajiMobileNewTask`.
