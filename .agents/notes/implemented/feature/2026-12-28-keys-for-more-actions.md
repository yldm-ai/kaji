# Agent Note: Keys for what took the pointer

Status: implemented

## Problem

Dictation, the external editor, a side chat, a new title, the message box, usage and the list of branches could be reached with the pointer, some also from the command center, but none had a key and none could be given one in Settings.

## Decision

- **They are actions like the others** (`state/shortcuts_reach.go`), so Settings lists them, a user can change their keys, and the command center shows them.
- Defaults: Mod+I writes a message, Mod+Shift+L dictates ("listen"), Mod+Alt+S asks in a side chat, Mod+Shift+B lists the branches, Mod+Shift+I shows usage, Mod+Shift+O opens the workspace in an editor. A new title has no key until the user gives it one, as it replaces a text and spends tokens.
- **The editor is the one a workspace was last opened in**, or the first installed one, and only one that reaches the host's folders. The header's menu uses the same code and sets the choice.
- Each is bound only where it applies, so its key does nothing on Home or in a folder without Git.

## Alternatives considered

- **Mod+Shift+D for dictation**: a terminal splits downwards with it.
- **A setting for the editor**: the last choice says the same without a question.

## Consequences

- Six more keys are taken by default. A key that the user had given to another action keeps doing that.
- The branch list is opened through the window's state (`ShellUIState.BranchMenuOpen`), as the header owns the menu.

## Verification

`TestPreferredEditor`, `TestReachShortcutsWaitForAWorkspace` and `TestDefaultKeysAreFree` cover the rules, the scenario `TestKajiReachKeys` presses the keys in the app.
