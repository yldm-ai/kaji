# Agent Note: Terminals that wait stand in Needs you

Status: implemented

## Problem

An agent the user runs in a terminal reports through its hooks that it waits for an answer. Kaji showed that as a toast that goes away and as a dot on the terminal's tab, which only the open workspace has. Someone who came back to the computer saw "All clear" on Home while an agent waited. Hooks that could not be written into an agent's settings were only logged by the daemon, so the switch in Settings was on and nothing happened.

## Decision

- The app keeps the terminals of the connected computer that wait, of every workspace: it reads them once after it connects and then follows the daemon's `terminal_update` events, which already name every terminal.
- Needs you, on Home and in the sidebar, shows them above its workspaces, the longest wait first, and the command center lists them too. A sidebar narrowed by words or a label leaves them out. The badge on the app's icon and the count beside Home include them. Opening a terminal ends its wait, as before.
- The daemon keeps why the last change of the hooks failed and gives it to clients in `DaemonConfig.TerminalAgentHooksError`. Settings shows it in place of the description of the switch. The change is made before the daemon answers, so the answer already has it.

## Alternatives considered

- A row of its workspace instead of one of its own: the workspace can have a session that waits, works or failed at the same time, and its row speaks for that one.
- Terminals that finished as well: the user started those and often looks at them already, and they would fill the list.
- A notice when the hooks fail: it would come once at the start of the daemon, when often no app is connected.

## Consequences

- On a phone nothing changes, as the phone's app shows no terminals.
- Terminals of other computers than the connected one are not in the list: the app follows only sessions and workspaces there.

## Verification

- `TestWaitingTerminals`, `TestMergeWaitingTerminals`, `TestTerminalAgentHooksThatFailAreReported`.
- The scenario `TestKajiWaitingTerminals`, with a real terminal that reports as the hooks do.
