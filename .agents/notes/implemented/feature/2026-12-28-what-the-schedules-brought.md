# Agent Note: What the schedules brought

Status: implemented

## Problem

The answer of a scheduled run is kept with the run, but the app never showed it: the list of runs had only the time, the outcome and an error. Whoever has a schedule for the new issues, one for the dependencies and one for the backup had to open the runs of each and then each conversation to learn what the night had brought. Home shows failures and questions only, and a run that went well is neither.

## Decision

Automations has a third page, Results: the runs of all schedules of the last seven days, by day, each with the schedule's name, the time, the outcome and the beginning of the answer or the error. Above the days stand the runs that wait for the user: one with a question or a request nobody answered, and a failure nobody has seen. A press opens the conversation. The list of one schedule's runs shows the same beginning.

A run that a check skipped and a silent one that ended without a notice have nothing to tell. They are counted in one line under the list and stay in the list of their schedule. The daemon leaves them out of its answer, because a check that runs every minute would otherwise fill the hundred runs of an answer within two hours.

The daemon sends the beginning of each answer, not all of it. The page asks when it opens and each time a run begins or ends, which the snapshot of the runs already tells.

## Alternatives considered

- **Results on Home**: Home is for what needs the user. What went well would push that down.
- **A model that sums up the day**: it costs a call for every look and can leave out the one line that mattered.
- **One request per schedule from the app**: works with older daemons, but reads up to a thousand runs of each schedule to show a few.
- **A page that only shows such a conversation**: a run that asks for something could be read there and not answered.
- **Runs of workflows on the same page**: they have steps and no answer, and their own page lists the runs of all workflows already.

## Consequences

- With an older daemon the page is not there.
- Runs that are older than a week, or beyond the newest hundred, are found under their schedule.
- The page shows the schedules of the computer the app is connected to, as the other two do.
- A schedule that names only a folder, as `kaji schedule` makes one, runs in the workspace that has this folder as its root, and the first run makes one when the folder never had any. So the folder appears in the sidebar, its runs open like any conversation, and they get what every session of that workspace gets: its secrets, rules and MCP servers. What the agent may do without asking stays with the schedule.
- A workspace that the user archived is not brought back by a run. The runs then go on outside a workspace, as all of them did before, and their rows show the result and open nothing.

## Verification

`TestScheduleRunsInTheWorkspaceOfItsFolder` covers two runs that start together, a link to the folder, an archived workspace and a folder that is gone. `store/schedule_results_test.go` covers what counts as a result, `state/schedule_results_test.go` the days and what waits, and the scenario `TestKajiResultsOfSchedules` a window and a phone on one daemon.
