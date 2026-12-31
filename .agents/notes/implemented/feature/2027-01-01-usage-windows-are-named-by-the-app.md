# Agent Note: Usage windows are named by the app

Status: implemented

## Problem

The daemon names the quota windows of an account in English: "5-hour window", "7-day window · Opus", "Primary limit", "Credits balance". The Usage dialog, the sidebar, the phone's Usage page and the sheet of the context window showed these names in the Japanese and Chinese interface, beside counters that were translated. The same window also had two names, "7-day window" for Claude and "Weekly" for Codex.

## Decision

`UsageMetric.ID` and `DurationSeconds` say what a window is, and `usageview.MetricLabel` words them in the user's language. Every view asks it, or `shortMetricLabel` where space is tight.

- `UsageMetric.Scope` carries what the provider calls the model or feature that a window counts alone. The app puts it before its own words ("Opus · 週間の上限").
- Spend, billing periods and monthly credits, which had no ID, have one now. They keep their `Unit`, so they are balances and no windows (`state.IsUsageWindow`).
- The daemon's `Label` is shown for an ID that the app does not know, such as one of a plugin, and for a window of one model from an older daemon, which sends no `Scope`. `kaji usage` prints `Label` as before.

## Alternatives considered

- **Translating the labels by their English text**: `MetricValue` does that for the counters of the daemon's own history, which older daemons send without an ID. The labels of windows contain names of models and lengths, so a table of sentences would never be complete.
- **Taking the scope from the label, before its dot**: the order differs, "7-day window · Opus" and "Spark · Weekly", and an older daemon is served well enough by its own label.
- **An ID for the quotas of Cursor's automatic pool, Kimi, MiniMax, ZAI and OpenCode Go**: a metric with an ID and without a unit is a window that can be pinned and forecast, which is a change of its own.

## Consequences

- In English, Claude's "7-day window" and Codex's "Weekly" are both "Weekly window".
- A window whose length is not a whole number of minutes keeps the daemon's label.

## Verification

`TestWindowsAreNamedInTheUsersLanguage` covers lengths, scopes, unknown IDs and an older daemon in the three languages, `TestMetricValueInTheUsersLanguage` the balances. `TestDurationWindowNames` and the tests of the readers of Claude, Codex and Antigravity check the scope.
