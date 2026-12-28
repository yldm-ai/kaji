# Agent Note: One budget for the day over all automations

Status: implemented

## Problem

A turn, a session and a swarm could have a cost limit, but nothing limited what schedules, workflows, boards and bots spend together while nobody looks. Ten cheap schedules and a board with auto-run stay below every one of those limits and still cost a lot by the morning.

## Decision

- `automation_daily_max_cost_usd` (Settings > Models > "Budget per day for automations") is one amount for the host and its own day. 0, the default, is no limit. What was spent today is shown either way, where the automations are listed.
- Counted is what starts by itself: schedules, workflow runs that a time, a webhook or an event starts, cards that auto-run starts, what bots answer to people outside or start on their own, and the assignments of a managed studio. What the user starts by hand is neither counted nor held, also when it is the same workflow or bot. `kaji.automation` on a session names the automation its current turn works for; sessions it starts inherit it, and a message of the user takes it away.
- Turns at work run to their end when the budget is used up, so a day can end above it, and the line says by how much. After that no turn of an automation begins until the next day of the host. The day is a calendar day in the host's time zone, with 23 or 25 hours when the clocks change; `cronwake` tells the daemon when the zone changes.
- What cannot begin waits and is not lost: a prompt stays in the queue behind a stop card with "Continue once", a schedule is deferred to the start of the next day, a workflow waits before its next step that starts a session, auto-run starts no card, and a chat is told that the answer comes tomorrow. A prompt of the user goes before those that wait. The time limits of a run begin after the wait.
- The user gets one notice when the budget is reached, not one per session. Setting the limit below what is already spent gives no notice, because the user is looking.
- A turn whose cost is not known is not counted as nothing: the line names how many there were and of which provider. They do not stop the automations, since nobody can say what they cost.
- Only the host's settings change the budget. The tools of agents cannot: `set_session_limits` changes limits of a session and does not lift this one.

## Alternatives considered

- **Stop the turns that run when the budget is reached**: leaves half-done work in worktrees and cards that count as failed, which then stops auto-run and retries. The most it would save is the rest of a few turns, and those have limits of their own.
- **A budget for each schedule, bot and board**: does not answer what a day costs, and ten small budgets add up to a large one.
- **Count what the user starts as well**: then a day of own work would stop the automations, and the number would no longer say what they cost.
- **Skip a schedule whose time falls into the wait**: its work would be missing the next morning without anybody having decided so.
- **Estimate unknown costs from the tokens**: a guess would look like a sum. The number of turns says what is missing.

## Consequences

The day's sum is kept in the store and survives a restart. A lead whose child waits for the next day hears that it waits and until when, and later how it ended. Work on another host counts against the budget of that host.

## Verification required

`TestAutomationsShareOneBudgetForTheDay`, `TestRaisingTheBudgetOfTheDayGoesOnAtOnce`, `TestSessionsThatAnAutomationStartsShareItsBudget`, `TestUnknownCostsOfTheDayAreNamed`, `TestBudgetOfTheDaySurvivesARestart`, `TestLeadsFollowASessionThatWaitsForTomorrow`, `TestBotsWaitForTheBudgetOfTheDay`, `TestAutomationsSayWhatTheyCostToday`, and the day-budget tests of the schedule, boards and workflows packages.
