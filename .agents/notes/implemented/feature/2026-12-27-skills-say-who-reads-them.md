# Agent Note: Discovered skills say who reads them

Status: implemented

## Problem

Settings list the skills found in the project and in the home folder with a word like "user" beside each. A skill in one agent's folder is invisible to the others, and nothing in the list said so: somebody who put a skill into `.claude/skills` and then used Codex could not see why it did nothing.

## Decision

- **The daemon says which agents read the folders a skill is in** (`AgentSkill.Agents`), from what their documentation names: `.agents/skills` by Codex, Gemini CLI, OpenCode, Copilot, Pi and OMP; `.claude/skills` by Claude Code and OpenCode, and in a project by Copilot and OMP too. A skill in several folders is listed once, as before, with the agents of all of them.
- **The app names those that are installed on the host**, and the folder, in one line under the description. The badge says Project, Yours or Kaji in the language of the app.
- `kaji skill ls` prints the agents too, whether installed or not.

## Alternatives considered

- **Asking each agent for its skills**: only some answer, and each only for a running session.
- **Leaving out agents with settings that widen the folders**: Pi and OMP can be told to read more; the list says what holds without that.

## Consequences

- Cursor is not named, since its documentation could not be read when this was made. A skill in `skills/` of a project or in Kaji's own folder names no agent.
- The list of readers has to follow the agents when they change their folders.

## Verification required

`TestDiscoverSkillsPrecedence` for the agents, `TestKajiWorkflowsSkillsVisualAcceptance` for the list.
