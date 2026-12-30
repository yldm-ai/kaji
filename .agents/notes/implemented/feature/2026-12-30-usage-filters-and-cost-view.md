# Agent Note: Composable usage filters, workdir tracking, and token/cost views

Status: implemented

## Problem

The usage history recorded provider, model, and project per turn, and the phone usage page already aggregated multiple hosts via `UsageFleet`, but users still had three gaps when analyzing token and spend usage:

1. Working directory (`workdir`) was not persisted on `usage_records`, so turns across separate git worktrees or subdirectories of a project could not be distinguished.
2. Desktop usage (`UsageDialog`) had no server selector (`UsageFleet` was only wired on the phone), and neither desktop nor CLI supported composable filters by time window (24h hourly or custom date range), provider, model, server, or workdir.
3. Charts, calendar heatmaps, and breakdown tables always scaled and sorted by tokens, even when users wanted to inspect USD spend.

## Decision

Extend the usage history schema, protocol helpers, CLI, desktop dialog, and phone page so users can slice recorded turns across time, server, provider, model, and working directory and switch between token and cost metrics without hardcoding provider lists or model pricing tables.

- **Persist `workdir` on `usage_records`**: `UsageRecord.Workdir` and `UsageHistoryRow.Workdir` record the session's `Cwd` on each settled turn. An idempotent `ALTER TABLE usage_records ADD COLUMN workdir TEXT NOT NULL DEFAULT ''` migration upgrades existing databases while keeping older records valid. Both the in-memory `usageLog` aggregator and SQL fallback group by `(period, provider, model, project_id, workdir)`.
- **Preserve provider-reported costs without synthetic pricing**: Cost filtering, cost-scaled bars/calendar levels, and `SortUsageTotalsByCost` operate strictly on provider-reported `CostUSD` and `CostUnknown` recorded per turn (consistent with [usage history](./2026-12-26-usage-history.md)). No hardcoded model pricing tables are introduced.
- **Keep time boundaries client-driven**: `protocol.UsageHistoryHours` (for 24h hourly buckets) and `protocol.UsageHistoryRange` (for inclusive custom date ranges up to `MaxUsageHistoryPeriods`) generate `Starts` timestamps using the existing `usage.history` RPC without changing the wire request format.
- **Client-side composable facet filtering with dynamic options**: `protocol.UsageHistoryFilter` filters `UsageHistoryRow` slices by provider, model, project, workdir, and server (ID or name). `state.UsageHistoryState` derives available provider, model, and workdir choices dynamically from loaded rows so custom and future providers appear automatically.
- **Wire `UsageFleet` into desktop `UsageDialog`**: Desktop exposes a server selector (`All computers`, active host, or any online remote host) whenever remote hosts exist, matching the fleet model documented in [the phone's usage page](./2026-12-29-the-phones-usage-page-is-about-the-whole-fleet.md). `joinHistoriesWithNames` stamps `ServerID` and `ServerName` on rows so the breakdown table can group by host when multiple hosts are present.
- **CLI parity**: `kaji usage history` adds `--hours`, `--from`, `--to`, `--provider`, `--model`, `--project`, `--workdir`, `--sort tokens|cost`, and `--by hour|workdir|server`.

## Alternatives considered

- **Add server-side filter parameters to `usage.history` RPC**: Would reduce payload size on very large histories, but requires older daemons to fail or ignore unknown filter fields during fleet fan-out and duplicates filtering logic across SQL and in-memory log paths. Because `usage.history` already returns pre-aggregated period buckets rather than raw turn rows, filtering aggregated rows client-side works uniformly across mixed daemon versions.
- **Estimate USD cost from hardcoded per-model token rates**: Would fill in costs for providers that omit spend, but hardcoded rate tables drift as providers change pricing, add models, or apply tier/cache discounts. Recording exact provider-reported spend and marking `CostUnknown` remains more accurate.
- **Derive workdir from the workspace table on read**: Fails once a worktree or workspace is deleted, breaking the invariant that usage history outlives sessions and workspaces.

## Consequences

- **Benefits**: Users on desktop, phone, and CLI can isolate spend and token spikes by hour, custom date range, server, provider, model, or worktree/workdir, and sort/visualize either tokens or USD spend. Existing daemons without `workdir` still interoperate cleanly with newer clients.
- **Costs**: Adding `workdir` to the aggregation key increases distinct bucket counts when a single project runs across many worktrees, and turns recorded before this migration have an empty `workdir`. Because `usageHistoryFromLog` packs `(provider, model, project, workdir)` IDs into a `uint64` key (`16` bits per ID), each string table remains bounded to 65,535 distinct values per daemon process before falling back to SQL.

## Verification

- `packages/protocol`: `TestUsageHistoryHoursAndRange`, `TestUsageHistoryFilterAndCostSort`
- `packages/daemon/store`: `TestUsageHistoryWorkdirGrouping`, `TestUsageRecordsOfAnEarlierVersion`, `TestPass7UsageHistoryParity_LogVsUniformSQLVsStreamSQL` (including `Workdir` parity across log, uniform SQL, and streaming SQL paths)
- `packages/daemon/agents/session`: `TestTurnsAreRecordedInTheUsageHistory`
- `apps/cli/internal/sessioncmd`: `TestUsageHistoryFilterSortAndNewGroupings`
- `apps/internal/state` and `apps/internal/ui/usageview`: `TestJoinHistories`, `TestHistoryBarsCostAndHourly`, `TestHistoryTotalsMetricAndNewGroupings`, `TestEqualityLooksAtEveryField`
