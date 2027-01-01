# Agent Note: A generated text needs no agent

Status: implemented

## Problem

Titles, recaps, suggested replies, translations, commit messages and the like are written by a turn of a coding agent (`metadata.GenerateWithFallback`). With Claude Code that turn started as a whole agent in plan mode:

- It carried the tools, MCP servers, skills, hooks and CLAUDE.md files of the user. On a computer with 68 MCP servers and 200 skills, the title of a session took 55,000 tokens and 7.6 seconds.
- The model was not the small one that `ResolveCandidates` chose. In plan mode Claude Code answers for Haiku with Sonnet, which a user can have mapped to Opus.

One title cost $0.42, next to a session that cost $0.52. Every one also left a conversation among those that Claude Code and Codex offer to resume.

## Decision

`TurnRequest.TextOnly` marks a turn that only answers its prompt with a text. Claude Code then starts in its default mode with no tools, no MCP servers, no skills, no hooks, a system prompt of one sentence, and saves nothing. Codex starts an ephemeral thread. Other agents ignore the mark and keep plan mode.

CLAUDE.md files stay out, unless the schema of the text says that it follows them (`Schema.Instructions`). Those are the commit message, the pull request, the name of a workspace with its branch, an improved prompt and the plan of a board.

The reviewer of the auto mode is left as it was (`Schema.Agent`). Its verdict takes the place of the user's approval, and without plan mode it would change from Sonnet to Haiku.

## Alternatives considered

- **Only leaving plan mode**: the right model, but still 55,000 tokens and eight seconds.
- **`--safe-mode`**, which does most of it with one flag: releases of Claude Code that do not know it refuse to start, and it cannot keep the CLAUDE.md files.
- **`--bare`**: it does not sign in with a subscription.
- **Codex without AGENTS.md, apps and its own instructions**: `project_doc_max_bytes` does not cover the file in the home directory, and the rest saved 3,500 to 6,500 of 31,000 tokens of a small model.

## Consequences

- A title is no longer influenced by a language that only CLAUDE.md or a hook asks for. The prompts ask for the language of the user already.
- CLAUDE.md is kept out by `CLAUDE_CODE_DISABLE_CLAUDE_MDS`, as there is no flag for this alone. Should a release ignore it, the text costs more and nothing breaks.

## Verification

- With Claude Code 2.1.358 the same title took 671 tokens of Haiku, 2.1 seconds and $0.0001. With the instructions of the user it took 22,600 tokens and $0.005.
- `TestClaudeTextOnlyTurnCarriesNothing`, `TestGeneratedTextsNeedNoAgent` and `TestCodexKeepsItsOwnInstructions`.
