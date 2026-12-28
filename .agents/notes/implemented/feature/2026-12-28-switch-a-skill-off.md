# Agent Note: Switch a skill off

Status: implemented

## Problem

Every skill in the shared folders takes room in the context of each session and may be picked when it does not fit. The only ways out were to delete it or to edit the settings of every agent by hand.

## Decision

- **A switch beside each skill in the settings, and `kaji skill off` and `on`**, for one computer (`DaemonConfig.DisabledSkills`). A skill goes by the name of its folder, as agents tell them apart, so the switch holds for the project's and the user's copy alike. The files stay where they are.
- **Sessions of Kaji are told for the session only**; no settings file of an agent is written. Kaji's own agent does not list the skill. Claude Code gets `skillOverrides` with `off` through `--settings`, and Codex gets `skills.config` entries with `enabled = false`, both of which their documentation names. Codex joins them with the entries of the user's own settings, as its source at 0.180.0 shows. Both also get the name the skill gives itself, when it differs from the folder's.
- **The row says who still finds a skill that is off.** OpenCode, Gemini CLI, Copilot, Pi and OMP read the shared folders themselves, and Kaji has no way to tell them for one session. OpenCode has rules in its settings file, whose form changed with its second version.
- The list after `$` in the message box leaves out what is off.
- Kaji's own bundled skills keep the switches they had, which take the files away.

## Alternatives considered

- **Moving the folder away**: works for every agent, but changes a repository or the user's home, and somebody else's update of the skill would bring it back.
- **Writing into the settings of the agents**: would hold outside of Kaji as well, where nobody asked for it.

## Consequences

- A turn that runs keeps what it began with; the next one follows the switch. Claude Code is started anew for it.
- A skill that is installed later under a name that is off stays off.
- The last address of a computer could not be taken away in the settings, because an empty list was left out when saving and read as "not known to this app". The new list would have had the same fault, so both are now always sent.

## Verification

`TestSkillsThatAreOff`, `TestDiscoverSkillsPrecedence`, the tests of `kajiSkills`, the addresses test with both settings, and `TestASkillIsSwitchedOff` in the app. No session of Claude Code or Codex was started with it.
