# Agent Note: Look Around allows bot_suggest and read-only tools without opening write access

Status: implemented

## Problem

An unattended Look Around scan runs in `plan` mode with `kaji.bot_role=look_around`. Its permission callback in `packages/daemon/agents/session/manager.go` unconditionally denied every permission request with `"Look Around is strictly read-only; propose actions via bot_suggest instead."`. Providers that ask permission for MCP tools in `plan` mode (such as Claude Code, Kaji's built-in agent, and Antigravity over ACP) therefore had `mcp__kaji__bot_suggest` itself intercepted and denied, so Look Around sessions finished and archived without registering any suggestions. At the MCP server layer, `bot_suggest` and the read-only bot tools (`bot_list`, `bot_group_list`, `bot_read_memory`, `bot_list_items`) were also omitted from `readOnlyMayCall` and `Reads`, while non-bot mutating Kaji MCP tools were not blocked for `look_around` callers.

## Decision

- **Classify Look Around permission requests instead of blanket-denying them** (`Manager.lookAroundPermissionDecision` and `Manager.lookAroundAllows` in `packages/daemon/agents/session/own_tools.go`). For `kaji.bot_role=look_around`, both `AskPermission` and `AskPermissionResponse` allow:
  - `mcp__kaji__bot_suggest` and Kaji non-browser read tools (`RuntimeTools.Reads`) only when `Manager.ownServer(snap)` verifies the `kaji` MCP server belongs to this daemon.
  - Non-credential file reads (`autoreview.KindRead` where `autoreview.Classify` returns `Allow`) and strictly read-only shell commands (`autoreview.Reads` on `KindShell`).
  - Everything else (mutating Kaji MCP tools, browser tools, external MCP servers, a user-configured `kaji` server, edits, network fetches, credential reads, and mutating shell commands) is denied with the Look Around read-only message. Tool hooks still wrap the callbacks and can deny first.
- **Allow `bot_suggest` without an interactive permission prompt on Kaji's own server** by adding `"bot_suggest"` to `toolsWithoutQuestion` in `packages/daemon/agents/session/own_tools.go` (alongside `report_progress`, `canvas_look`, and `canvas_draw`, see [sessions report and paint without asking the user](2026-12-27-workers-report-and-paint-without-asking.md)). A suggestion only queues a proposal for owner approval and never executes until accepted.
- **Enforce matching scope at the MCP server** (`packages/daemon/agents/mcp/principal.go` and `server.go`):
  - Keep read-only bot tools (`bot_list`, `bot_group_list`, `bot_read_memory`, `bot_list_items`) out of `toolPermissions` so outside MCP principals do not gain access to bot tools, while recognizing them in `mcp.Reads` and `readOnlyMayCall`.
  - Include `bot_suggest` in `readOnlyMayCall` and `lookAroundMayCall`, and refuse non-`lookAroundMayCall` tools (including mutating session/workspace/terminal/forge tools and all browser tools) when the caller has `kaji.bot_role=look_around`.

## Alternatives considered

- **Allow every `mcp__kaji__*` tool in Look Around**: side chats held to `ReadOnly` do this at the session permission layer because the MCP server blocks mutating tools for `snap.ReadOnly`. Doing so for Look Around without per-tool classification at the permission layer would grant unrelated write access through any Kaji MCP tool if a caller bypassed or lacked MCP-side checks, and would trust a user-configured MCP server named `kaji`.
- **Add bot tools to `toolPermissions` as `PermWorkspaceRead`**: would automatically include them in `mcp.Reads` and `readOnlyMayCall`, but would also expose bot tools to outside read-only MCP principals (`MCPClientRead`), which should not receive bot tools or register suggestions.
- **Rely on `parseLookAroundJSON` fallback in the final assistant reply**: brittle because when `bot_suggest` fails with a permission denial, agents report the denial in prose rather than emitting a raw JSON array.

## Consequences

- Look Around scans on Claude Code, Kaji, ACP/Antigravity, and Codex can register suggestions through `mcp__kaji__bot_suggest` and read bot/workspace state without waiting for interactive approval.
- Mutating tools (file edits, shell writes, credential reads, network fetches, browser tools, external MCP tools, and mutating Kaji MCP tools) stay blocked both in the session permission classifier and at the MCP server boundary.
- Outside MCP principals keep the exact same tool catalog and permission grants as before.

## Verification

- `TestLookAroundPermissionClassification` and `TestLookAroundToolHooksCanStillBlockBotSuggest` in `packages/daemon/agents/session/look_around_permission_test.go`, plus `TestReportsAndPaintingAskNobody` in `own_tools_test.go`.
- `TestReadOnlyAndLookAroundBotSuggestScope` in `packages/daemon/agents/mcp/read_only_test.go`.
- `TestLookAroundRegistersSuggestionsViaBotSuggestOverMCP` in `packages/daemon/server/look_around_suggest_test.go`, exercising a real daemon HTTP MCP server and `RunBotLookAround` end-to-end.
