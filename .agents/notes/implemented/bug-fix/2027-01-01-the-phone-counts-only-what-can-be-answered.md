# Agent Note: The phone counts as waiting only what can be answered

Status: implemented

## Problem

The phone said that 23 conversations needed input while `kaji question ls` and `kaji permit ls` were empty and one host was offline. [A session that stopped with a need is blocked](2027-01-01-a-session-that-stopped-with-a-need-is-blocked.md) had narrowed `needs_input` to open requests, and the control center lists `blocked` apart from it. The phone still put three things under "Needs input" that the center leaves out of `needsInput`:

- sessions that are `blocked`,
- requests of a host that is offline, which no answer reaches,
- in Activity, sessions with the mark of a request that is gone.

The filter of the Workspaces page also counted turns that a usage limit stopped, which go on by themselves.

## Decision

- **"Needs input" is an open request on a host that is not away.** This holds for the filter and the tab's number in Activity, for All sessions and for Workspaces.
- **"Blocked" is a filter and a group of its own**, in Activity (`ControlBlocked`) and in All sessions (`SessionsBlocked`). It has the blocked sessions, and what waits on a host that is away. Blocked rows stay under Active and above the others, in the color of what waits, with what they need as their text. The filters by status still add up to All.
- **The Workspaces page has it too**, as a pill, in its groups and on its rows (`stuck`, `AppState.HostWorkspaceBlocked`). It went by `AttentionKind` alone, for which a blocked session is one that finished, so the page called unread what Activity called blocked. What waits in the same workspace, failed or is at work goes first. The kind itself stays as it is, since the order of the inbox, the sounds and the badges of all clients go by it.
- **A computer's card counts the sessions at work by the same categories** (`AppState.RunningOn`) where the app follows them. `DaemonStatus.RunningSessions` is a measure of load: it has the turns that wait for an answer, and leaves out those that wait for their usage limit.
- **Team's row of the primary bot says what its own conversation asks**, as the rows of the other bots do. It is in no list below its row, so a question of it showed nowhere in Team.
- **A bot's row in Activity has all of its conversations that ask, and those of its own that are at work** (`botChats`). The daemon starts another conversation when a bot asks it something while the one of its page is busy or stopped. That one has no workspace, so it had no row: a permission it asked for was on no list but All sessions, and the bot that had asked waited for good. One that is done or failed stays out, as the bot's page cannot mark it as read.
- **`StatusBlocked` belongs to the app.** The task ledger has no such status, for the reasons in the note above.
- **A mark without a request counts only where the list is a copy.** `keepSession` takes the requests out of what the phone stores, so after a start the mark is all that is known. In a live list it is left over, as `protocol.SessionHookState` has it.
- **When only the phone is offline, its active host is not taken to be away.** What waited there keeps its status, since nobody has said that the host is gone. Once another host answers the phone directly, it is the active one that is gone, and it is treated like any other (`AppState.ActiveHostAway`). A host reached through the active one proves nothing, as it goes with it.
- **The inbox and the history of the desktop apps have the same group**, as they use the same categories.

This replaces the part about `Progress.Needs` and waiting counts in [ghost waiting-input reconciliation](2026-12-30-ghost-waiting-input-reconciliation-and-phone-display.md), and adds a sixth status to [the phone sorts its sessions by ledger status](../feature/2026-12-27-the-phone-sorts-sessions-by-ledger-status.md).

## Alternatives considered

- **Count blocked sessions as done**: the number would be right without a new filter. They need somebody, and nobody would find them.
- **Archive or answer the blocked sessions**: it empties the list once. The next session that stops with a need brings the number back, and the needs are real.
- **Have the control center count blocked sessions as waiting again**: then the digest names sessions for which `question ls` and `permit ls` show nothing, which is what the narrower state repaired.
- **Leave out the sessions of a host that is away**: the numbers agree, but what was asked there is forgotten until the host is back.

## Consequences

- Activity has one row for each conversation. Two sessions of one workspace that both ask count once there and twice in All sessions and at the control center.
- A mission whose result waits to be accepted counts as waiting in Activity and has a card. It is no permission and no question, so the control center does not count it.
- A snoozed conversation that asks is under "Snoozed" on the phone, and the control center counts it.

## Verification

`TestWaitingIsWhatTheControlCenterCounts` has 20 blocked sessions, two left-over marks and an offline host that asked: both lists count none as waiting, and one once a permission is asked. `TestACopyKeepsWhatWaited` covers the copy, `TestControlHosts` a host that is away, `TestWaitingOfTheActiveComputerIsBlockedWhileAnotherAnswers` the active one, `TestSessionCategoriesAddUp` and `TestControlCountsAddUp` the sums, `TestControlRowsSayTheirStatus` the filter and the row on the page, `TestPhoneSpacesShowWhatIsBlocked` the Workspaces page, `TestHostsTabCountsWorkAsTheListsDo` the cards of the computers, `TestTeamSaysWhatThePrimaryBotAsks` the row in Team, and `TestABotsOtherConversationIsInItsRow` the other conversations of a bot.
