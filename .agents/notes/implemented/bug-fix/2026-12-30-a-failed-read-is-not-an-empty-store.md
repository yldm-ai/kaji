# Agent Note: A failed read is not an empty store

Status: implemented

## Problem

Several parts of the daemon keep a state in memory that they read once, when the daemon starts or when something is first used, and write back whole. When that read failed, or one record in it did not parse, they went on as if nothing had been saved. The next write then put the empty state over the real one, or the missing entry was made a second time:

- The money that automations have spent today started at zero again, and with it the budget of the day.
- A trigger on a pull request took the current state as its first one, so what had happened in between started no run.
- The watches of pull requests that sessions had asked for were gone after the next session asked for one.
- A lock that a session held was free for the next one that asked.
- One control task that did not parse hid all of them, so a key given out again started a second session.
- The ledger replaced the record of a dispatched task by one that knew neither who had dispatched it nor its history.
- Removing a project left the sign-in of an MCP server behind when a server's settings did not parse. A project that is added again has the same ID.
- The variables of a workspace were put together without those of its project when the workspace could not be read.
- A main bot that the configuration names and that is gone made every request for it fail.

## Decision

- **A state that could not be read is unread, not empty.** Its owner remembers that, reads it again before the next change, and writes nothing over it until that works. What came in meanwhile is added to what was saved.
- **An answer that depends on it is an error meanwhile**, wherever a wrong "there is none" would start, give away or delete something: a lock, a control task, a watch that is to end, the variables of a process.
- **A record that does not parse stands for itself.** The others are used, and the one is logged. A control task is refused by its key until the user overrides it. Where the content can never be read, as with the state of a trigger, the owner starts over and says so in the log. Every list of the store that leaves a row out names it in the log, a push device by its row and not by its token. A subagent on another computer that is still to be stopped is kept as far as its record can be read, because nobody else would stop it.
- **What is deleted with something else is found by its columns**, not by a record that has to parse first: `Store.McpServerNames`, `Store.WorkspaceProject`.
- **Only a main bot that is certainly missing is made again.** A read that fails leaves the name in the configuration.

The getters of the store follow this already: `ok` is false without an error only for a record that does not exist.

## Alternatives considered

- **Refusing to start the daemon.** Nothing could be written over. One damaged record would then keep every session away, which the store avoids on purpose.
- **Reading from the store each time instead of keeping a state.** There would be nothing to go stale. The budget is asked for with each answer of an agent, and the watches live in a file.
- **Moving the unreadable state aside and starting over.** It keeps the data for a person who looks for it. A read that failed once, for a full table of open files for example, would cost the state all the same.

## Consequences

- While the store cannot be read, locks and control tasks are refused with the reason instead of being given out.
- A lock whose own record does not parse counts as free, because nobody could release it. The log names it.
- New code that keeps a state in memory and writes it back has to tell a failed first read from an empty one.

## Verification

- `packages/daemon/agents/session/day_budget_unread_test.go`, `packages/daemon/agents/session/prwatch/triggers_unread_test.go`, `packages/daemon/agents/session/prwatch/watches_unread_test.go`, `packages/daemon/agents/session/locks/unread_test.go`: the first read fails, something changes, and the saved state is still there with the change.
- `packages/daemon/server/unread_state_test.go`: a control task, a task record and the settings of an MCP server that do not parse.
- `packages/daemon/system/secrets/unreadable_test.go`, `packages/daemon/automation/bots/primary_missing_test.go`.
- `packages/daemon/store/damage_lists_test.go`: a damaged row in each list, and the stop of a subagent whose record is damaged.
- `packages/daemon/automation/workflows/unread_runs_test.go`.
