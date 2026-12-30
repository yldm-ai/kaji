# Agent Note: Lightweight knowledge index injection with optimistic locking

Status: implemented

## Problem

Reusable agent knowledge in Kaji was split between human-approved full-body `StoredRule` records (`rules` table), filesystem skill packages, and per-bot markdown files. Stored rules inject their entire bodies verbatim into every new session's system prompt, have no `experience` taxonomy or on-demand `get` tool, and use higher-version-wins merge semantics rather than strict compare-and-swap (CAS) optimistic locking. Concurrent writers could silently clobber edits, and large bodies inflated prompt context before a session needed them.

## Decision

- **Dedicated `knowledge_entries` SQLite table** (`packages/daemon/store/knowledge.go`) stores structured entries across three kinds (`experience`, `rule`, `skill`) and three scopes (`project`, `host`, `global`), keyed uniquely among active rows by `(kind, scope, project_id, key)`.
- **Lightweight index injection**: `session.Manager.create` injects a single `<kaji-knowledge-index>` block containing only entry metadata (`id`, `kind`, `scope`, `key`, `version`, `title`, `summary`, `tags`), never full `body` text. The index obeys `DaemonConfig.KnowledgeIndexMaxBytes` (default `protocol.DefaultKnowledgeIndexMaxBytes` = 8192 bytes), escapes closing tags, appends an overflow count when truncated, and is skipped when `SessionConfig.NoRules` is set.
- **On-demand CRUD with strict optimistic locking**:
  - A lookup by key within a project and without a scope falls back to the host and global entries, as the index names those too. A deletion does not.
  - Daemon RPCs (`knowledge.{list,get,set,delete}.request`), client SDK (`packages/client/knowledge.go`), CLI (`kaji knowledge ls|get|set|rm`), and MCP tools (`knowledge_list`, `knowledge_get`, `knowledge_set`, `knowledge_delete`) expose metadata-only listing, full-body retrieval, and version-checked mutations.
  - `SetKnowledge` and `DeleteKnowledge` execute inside a SQLite write transaction and verify `expectedVersion` (`0` for create-only, current version for update/delete). On mismatch, they return `*store.KnowledgeConflictError` carrying the latest version and entry; MCP tools surface this as a structured conflict object so concurrent agents can merge and retry.
  - `StoredRule` RPCs (`rule.save`, `rule.delete`) also accept an optional `expectedVersion` (`SaveRuleChecked`) for callers that want strict CAS without breaking higher-version-wins app sync when omitted.
- **Security and permissions**: `StoredRule` remains human-approved for mandatory session instructions (`propose_project_rule`). Knowledge writes need `PermWorkspaceManage` (project scope) and `PermDaemonManage` (host/global scope), over RPC and for outside MCP clients alike, because the index reaches the prompt of every later session without an approval. An update that names an entry by its ID needs the right for the scope it has as well as for the one it gets, and MCP checks the grants the client has now, not those of when it connected. Writes stamp non-owner authors, and MCP `knowledge_set` redacts known workspace secrets, also in tags.

## Alternatives considered

- **Replace `StoredRule` with `knowledge_entries`**: Strongest argument — a single table avoids two concepts. Rejected because `StoredRule` has an established human-approval security contract ([the host keeps rules](2026-12-26-the-host-keeps-rules.md)) and multi-device sync protocol that existing desktop/phone clients depend on.
- **Inject full knowledge bodies into system prompts**: Strongest argument — eliminates a tool round-trip when an entry is needed. Rejected because body sizes grow unboundedly and bloat context for sessions that never need most entries; a bounded metadata index lets sessions pull only relevant entries via `knowledge_get`.
- **Last-write-wins overwrites without version preconditions**: Strongest argument — simpler API. Rejected because parallel sessions editing the same project experience or runbook would silently lose updates.

## Consequences

- **Benefits**: Sessions start with a small, bounded map of available experiences, rules, and skills and fetch details only when relevant; concurrent agents and CLI/RPC users cannot silently overwrite each other's edits.
- **Costs**: Fetching a knowledge entry's full body requires one `knowledge_get` tool call, and callers updating an entry must pass `expectedVersion` (and handle conflicts on concurrent edits).

## Verification

- `packages/daemon/store/knowledge_test.go`: CRUD, lightweight listing, concurrent CAS conflict detection, tombstone re-create, and `SaveRuleChecked` CAS.
- `packages/daemon/agents/session/knowledge_test.go`: lightweight index injection (no body leakage), byte-budget truncation, tag escaping, project isolation, and `NoRules` opt-out.
- `packages/daemon/agents/mcp/tools_knowledge_test.go`: MCP `knowledge_list`, `knowledge_get`, `knowledge_set`, and `knowledge_delete` with structured conflict handling.
- `packages/daemon/server/knowledge_test.go`: end-to-end RPC, RBAC scope enforcement, `knowledge.changed` broadcast, and `StoredRule` optimistic lock checks.
