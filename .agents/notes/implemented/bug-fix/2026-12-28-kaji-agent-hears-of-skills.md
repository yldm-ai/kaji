# Agent Note: Kaji's own agent hears of the skills on the computer

Status: implemented

## Problem

Skills a user installed or a project keeps reached every agent but Kaji's own. It has no loader of its own, and Kaji never told it of them, so a skill that worked with Claude Code or Codex did nothing after switching to the Kaji agent. Skills in `~/.kaji/skills` were read by no agent at all.

## Decision

- **A session of the Kaji agent is told the name, the description and the file of each skill** and reads the file when the work calls for it, as `nsgo-agio` offers it (`StartOptions.Skills`).
- **The folders are those the other agents share**: `.agents/skills` and `.claude/skills`, from the session's folder up to the root of its repository, then in the user's home, then `~/.kaji/skills`. A name counts once and the closest folder wins.
- **A repository names only what is inside it.** The description goes to the model service, so a link that leads out of the repository is passed over, as for its rules. The user's own folders may link anywhere.
- **The list takes 16 KB at most, and a twentieth of a context whose size is known.** Skills that find no room are not named one by one; the agent is told the folder instead.
- **A turn without a session**, such as one that names a branch, hears of none.
- Settings and `kaji skill ls` name Kaji among the readers.

## Alternatives considered

- **All skills whatever their number**: several dozen are common, and their descriptions would fill a small local model's context before the first message.
- **A tool that searches skills**: a small model would have to think of it first, and every request would carry its description.

## Consequences

- A new or changed skill changes the start of the prompt, so the service's cache of the conversation begins anew once.
- `skills/` in a project is still read by no agent, since it often holds skills the project makes for others.

## Verification

`TestKajiSkills` covers the folders, their order, links and the limit, `TestKajiAgentHearsOfItsSkills` what the model service gets, `TestDiscoverSkillsPrecedence` the readers.
